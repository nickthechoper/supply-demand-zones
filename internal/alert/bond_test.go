package alert

import (
	"bytes"
	"image/png"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"supplydemand/internal/finra"
	"supplydemand/internal/store"
)

var bondNow = time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)

func yieldSeries(last time.Time, yields ...float64) []finra.DailyYield {
	out := make([]finra.DailyYield, len(yields))
	for i, y := range yields {
		date := last.AddDate(0, 0, i-len(yields)+1)
		out[i] = finra.DailyYield{Date: date.Format(time.DateOnly), YieldPct: y, Trades: 5}
	}
	return out
}

func choppy(days int, base, swing float64) []float64 {
	out := make([]float64, days)
	for i := range out {
		out[i] = base
		if i%2 == 1 {
			out[i] += swing
		}
	}
	return out
}

func noisy(days int, base, amp float64) []float64 {
	out := make([]float64, days)
	for i := range out {
		out[i] = base + amp*math.Sin(float64(i)*1.7)
	}
	return out
}

func climb(start float64, stepsBp ...float64) []float64 {
	out := make([]float64, len(stepsBp))
	y := start
	for i, s := range stepsBp {
		y += s / 100
		out[i] = y
	}
	return out
}

func joined(parts ...[]float64) []float64 {
	var out []float64
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func newBondChecker(t *testing.T, history *[]finra.DailyYield) (*BondChecker, *fakeMailer, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UpsertSymbol("TEST"); err != nil {
		t.Fatal(err)
	}
	coupon, yield := 9.0, 12.0
	if err := st.SetBonds("TEST", []finra.Bond{{
		Symbol:    "TEST1",
		CouponPct: &coupon,
		Maturity:  "2031-02-01",
		YieldPct:  &yield,
		LastTrade: "2026-10-14",
	}}); err != nil {
		t.Fatal(err)
	}

	mailer := &fakeMailer{}
	checker := NewBond(BondConfig{
		Store:       st,
		Mailer:      mailer,
		To:          []string{"me@example.com"},
		Sigma:       3,
		MinMoveBp:   50,
		MinTrades:   3,
		HistoryDays: 180,
		TrendDays:   10,
		TrendSigma:  2,
		TrendShare:  0.6,
		History:     func(finra.Bond, int) ([]finra.DailyYield, error) { return *history, nil },
		Now:         func() time.Time { return bondNow },
	})
	return checker, mailer, st
}

func TestBondCheckAlertsOncePerSharpMove(t *testing.T) {
	var history []finra.DailyYield
	checker, mailer, _ := newBondChecker(t, &history)
	base := choppy(60, 12, 0.05)
	lastDay := bondNow.AddDate(0, 0, -1)

	step := func(latest float64, wantMails int, wantInSubject string) {
		t.Helper()
		history = yieldSeries(lastDay, append(append([]float64{}, base...), latest)...)
		checker.Check("TEST")
		if len(mailer.subjects) != wantMails {
			t.Fatalf("after latest yield %.2f: got %d mails %q, want %d", latest, len(mailer.subjects), mailer.subjects, wantMails)
		}
		if wantInSubject != "" && !strings.Contains(mailer.subjects[len(mailer.subjects)-1], wantInSubject) {
			t.Fatalf("subject %q does not mention %q", mailer.subjects[len(mailer.subjects)-1], wantInSubject)
		}
	}

	step(12.05, 0, "")
	step(13.50, 1, "jumped +145 bp")
	step(13.50, 1, "")
	step(12.05, 1, "")
	step(13.60, 2, "jumped")
	step(10.40, 3, "dropped")

	last := mailer.messages[len(mailer.messages)-1]
	if !strings.Contains(last.HTML, "Sharp jump") || !strings.Contains(last.Text, "Sharp jump") {
		t.Errorf("jump email does not name the rule that fired")
	}
}

func TestBondCheckIgnoresSmallStaleAndThinMoves(t *testing.T) {
	var history []finra.DailyYield
	checker, mailer, _ := newBondChecker(t, &history)

	history = yieldSeries(bondNow.AddDate(0, 0, -1), append(choppy(60, 5, 0.01), 5.3)...)
	checker.Check("TEST")
	if len(mailer.subjects) != 0 {
		t.Fatalf("a 30 bp move below the 50 bp floor sent %q", mailer.subjects)
	}

	history = yieldSeries(bondNow.AddDate(0, 0, -10), append(choppy(60, 12, 0.05), 14)...)
	checker.Check("TEST")
	if len(mailer.subjects) != 0 {
		t.Fatalf("a move from 10 days ago sent %q", mailer.subjects)
	}

	history = yieldSeries(bondNow.AddDate(0, 0, -1), append(choppy(60, 12, 0.05), 14)...)
	history[len(history)-1].Trades = 1
	checker.Check("TEST")
	if len(mailer.subjects) != 0 {
		t.Fatalf("a jump resting on a single trade sent %q", mailer.subjects)
	}
}

func TestSharpestMoveCatchesMultiDayRamp(t *testing.T) {
	yields := append(choppy(60, 12, 0.10), 12.15, 12.30, 12.45, 12.60, 12.75)
	move, ok := sharpestMove(yieldSeries(bondNow, yields...), 3, 50, 3)
	if !ok {
		t.Fatal("a 75 bp climb over 5 days was not flagged")
	}
	if move.Horizon != 5 || move.ChangeBp < 60 || move.Rule != ruleJump {
		t.Errorf("got %s horizon %d change %.0f bp; want the 5-day jump", move.Rule, move.Horizon, move.ChangeBp)
	}

	if _, ok := sharpestMove(yieldSeries(bondNow, 12, 13, 14), 3, 50, 3); ok {
		t.Error("flagged a move with too little history")
	}
	if _, ok := sharpestMove(yieldSeries(bondNow, yields...), 0, 50, 3); ok {
		t.Error("flagged a jump with the jump rule turned off")
	}
}

func TestTrendMoveCatchesAcceleratingClimb(t *testing.T) {
	yields := joined(noisy(60, 5, 0.04), []float64{5}, climb(5, 3, 4, -2, 5, 4, 8, 10, -3, 12, 15))
	m, ok := trendMove(yieldSeries(bondNow, yields...), 10, 2, 0.6, 50)
	if !ok {
		t.Fatal("a 56 bp climb that speeds up over 10 days was not flagged")
	}
	if m.Rule != ruleTrend || m.WithDays != 8 || math.Round(m.ChangeBp) != 56 {
		t.Errorf("got rule %s, %d days with the trend, %.1f bp", m.Rule, m.WithDays, m.ChangeBp)
	}
	if math.Round(m.EarlyBp) != 14 || math.Round(m.LateBp) != 42 || math.Round(m.BiggestDayBp) != 15 {
		t.Errorf("got early %.1f, late %.1f, biggest day %.1f bp", m.EarlyBp, m.LateBp, m.BiggestDayBp)
	}

	falling := joined(noisy(60, 5, 0.04), []float64{5}, climb(5, -3, -4, 2, -5, -4, -8, -10, 3, -12, -15))
	if m, ok := trendMove(yieldSeries(bondNow, falling...), 10, 2, 0.6, 50); !ok || m.direction() != "down" {
		t.Errorf("a building fall was not flagged as down: %v %+v", ok, m)
	}
}

func TestTrendMoveIgnoresNoise(t *testing.T) {
	cases := map[string][]float64{
		"single-day spike": joined(noisy(70, 5.8, 0.1), []float64{7.11}),
		"fading move":      joined(noisy(60, 5, 0.04), []float64{5}, climb(5, 15, 12, 10, 8, 6, 3, 2, 1, 1, 1)),
		"too few days up":  joined(noisy(60, 5, 0.04), []float64{5}, climb(5, 20, -5, 20, -5, -5, 20, -5, 20, -5, 20)),
		"too small":        joined(noisy(60, 5, 0.04), []float64{5}, climb(5, 1, 2, 2, 3, 3, 4, 5, 5, 6, 7)),
		"too little data":  climb(5, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13),
	}
	for name, yields := range cases {
		if m, ok := trendMove(yieldSeries(bondNow, yields...), 10, 2, 0.6, 50); ok {
			t.Errorf("%s: flagged as a trend: %+v", name, m)
		}
	}
}

func TestBondCheckTrendAlertsOnceAndStaysQuietUntilSettled(t *testing.T) {
	var history []finra.DailyYield
	checker, mailer, st := newBondChecker(t, &history)
	base := append(noisy(59, 5, 0.04), 5)
	ramp := climb(5, 3, 4, -2, 5, 4, 8, 10, -3, 12, 15)
	top := ramp[len(ramp)-1]

	run := func(yields []float64) {
		t.Helper()
		history = yieldSeries(bondNow.AddDate(0, 0, -1), yields...)
		checker.Check("TEST")
	}

	run(joined(base, ramp))
	if len(mailer.messages) != 1 || !strings.Contains(mailer.subjects[0], "climbing") {
		t.Fatalf("got mails %q, want one trend alert", mailer.subjects)
	}
	msg := mailer.messages[0]
	for _, want := range []string{"Building trend", "rose on 8 of the last 10 trading days", "cid:" + bondChartCID} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("trend email HTML is missing %q", want)
		}
	}
	if !strings.Contains(msg.Text, "Building trend") || strings.Contains(msg.Text, "<") {
		t.Errorf("plain-text part does not explain the rule or contains markup:\n%s", msg.Text)
	}
	if len(msg.Inline) != 1 || msg.Inline[0].ContentID != bondChartCID {
		t.Fatalf("chart was not attached inline: %+v", msg.Inline)
	}
	if _, err := png.Decode(bytes.NewReader(msg.Inline[0].Data)); err != nil {
		t.Fatalf("inline chart is not a PNG: %v", err)
	}

	plateau := []float64{top, top - 0.01, top, top - 0.01, top, top - 0.01}
	run(joined(base, ramp, plateau))
	if dir, _ := st.BondAlertDirection("TEST"); dir != "up" {
		t.Fatalf("alert re-armed while the yield was still %0.f bp up, direction %q", (top-5)*100, dir)
	}
	run(joined(base, ramp, plateau, climb(top, 3, 4, -2, 5, 4, 8, 10, -3, 12, 15)))
	if len(mailer.messages) != 1 {
		t.Fatalf("the same climb sent another mail: %q", mailer.subjects)
	}

	settled := make([]float64, 21)
	for i := range settled {
		settled[i] = top + 0.56
	}
	run(joined(base, ramp, plateau, climb(top, 3, 4, -2, 5, 4, 8, 10, -3, 12, 15), settled))
	if dir, _ := st.BondAlertDirection("TEST"); dir != "" {
		t.Fatalf("alert did not re-arm once the yield settled, direction %q", dir)
	}
}

func TestComposeGEStyleJump(t *testing.T) {
	var history []finra.DailyYield
	checker, _, _ := newBondChecker(t, &history)
	yields := joined(noisy(60, 5.85, 0.1), []float64{5.85, 5.75, 6.02, 5.70, 5.88, 5.73, 5.93, 5.85, 5.82, 7.11})
	history = yieldSeries(bondNow.AddDate(0, 0, -1), yields...)

	moves := checker.detect(history)
	if len(moves) != 1 || moves[0].Rule != ruleJump || moves[0].Horizon != 1 {
		t.Fatalf("got moves %+v, want only a 1-day sharp jump", moves)
	}
	coupon := 5.25
	email := checker.compose("GE (GE Aerospace)", finra.Bond{CUSIP: "36966TCC4", CouponPct: &coupon, Maturity: "2034-05-15", Moodys: "A2", SP: "A-"}, moves, history)
	if !strings.HasPrefix(email.Subject, "GE bond yield jumped +129 bp in 1 trading day to 7.11%") {
		t.Errorf("subject = %q", email.Subject)
	}
	for _, want := range []string{"5.82%", "7.11%", "+129 bp", "Sharp jump", "A2 / A-", "36966TCC4"} {
		if !strings.Contains(email.HTML, want) {
			t.Errorf("HTML is missing %q", want)
		}
	}
	if email.Chart == nil {
		t.Fatal("no chart drawn")
	}
	img, err := png.Decode(bytes.NewReader(email.Chart))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != chartW || b.Dy() != chartH {
		t.Errorf("chart is %dx%d", b.Dx(), b.Dy())
	}
	accent := 0
	for y := 0; y < chartH; y += 2 {
		for x := 0; x < chartW; x += 2 {
			r, g, b, a := img.At(x, y).RGBA()
			if a != 0xffff {
				t.Fatalf("chart pixel %d,%d is not opaque", x, y)
			}
			if r>>8 == uint32(chartUp.R) && g>>8 == uint32(chartUp.G) && b>>8 == uint32(chartUp.B) {
				accent++
			}
		}
	}
	if accent < 50 {
		t.Errorf("chart barely shows the move: %d accent pixels", accent)
	}
	if got := len(chartWindow(history, moves[0])); got < 20 || got > 33 {
		t.Errorf("chart covers %d days, want about a month", got)
	}
}
