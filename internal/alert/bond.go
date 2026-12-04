package alert

import (
	"fmt"
	"html"
	"log"
	"math"
	"strings"
	"time"

	"supplydemand/internal/bondhist"
	"supplydemand/internal/finra"
	"supplydemand/internal/mail"
	"supplydemand/internal/store"
)

const (
	minHistoryChanges = 20
	maxStaleDays      = 4
	recentDays        = 10
	chartDays         = 31
	minChartPoints    = 8
	maxTrendDayShare  = 0.5
)

var bondHorizons = []int{1, 5}

const (
	ruleJump  = "jump"
	ruleTrend = "trend"
)

type BondConfig struct {
	Store  *store.Store
	Mailer Mailer
	To     []string
	CC     []string
	BCC    []string

	Sigma       float64
	MinMoveBp   float64
	MinTrades   int
	HistoryDays int

	TrendDays  int
	TrendSigma float64
	TrendShare float64

	History func(b finra.Bond, days int) ([]finra.DailyYield, error)
	Now     func() time.Time
}

func (c BondConfig) Enabled() bool {
	return c.Sigma > 0 || c.TrendDays > 0
}

type BondChecker struct {
	cfg BondConfig
}

func NewBond(cfg BondConfig) *BondChecker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.History == nil {
		cfg.History = func(b finra.Bond, days int) ([]finra.DailyYield, error) {
			history, err := bondhist.Sync(cfg.Store, b)
			if err != nil {
				return nil, err
			}
			return bondhist.Since(history, cfg.Now().UTC().AddDate(0, 0, -days)), nil
		}
	}
	return &BondChecker{cfg: cfg}
}

type bondMove struct {
	Rule      string
	Horizon   int
	From      finra.DailyYield
	To        finra.DailyYield
	ChangeBp  float64
	TypicalBp float64
	Ratio     float64

	WithDays     int
	EarlyBp      float64
	LateBp       float64
	BiggestDayBp float64
}

func (m bondMove) direction() string {
	if m.ChangeBp > 0 {
		return "up"
	}
	return "down"
}

func (m bondMove) span() string {
	if m.Horizon == 1 {
		return "1 trading day"
	}
	return fmt.Sprintf("%d trading days", m.Horizon)
}

func typicalMove(history []finra.DailyYield, h int) (float64, bool) {
	n := len(history)
	count := n - 1 - h
	if h < 1 || count < minHistoryChanges {
		return 0, false
	}
	var sumSq float64
	for i := h; i < n-1; i++ {
		d := (history[i].YieldPct - history[i-h].YieldPct) * 100
		sumSq += d * d
	}
	typical := math.Sqrt(sumSq / float64(count))
	return typical, typical > 0
}

func sharpestMove(history []finra.DailyYield, sigma, minBp float64, minTrades int) (bondMove, bool) {
	n := len(history)
	var best bondMove
	found := false
	if sigma <= 0 || n == 0 || history[n-1].Trades < minTrades {
		return best, false
	}
	for _, h := range bondHorizons {
		typical, ok := typicalMove(history, h)
		if !ok {
			continue
		}
		change := (history[n-1].YieldPct - history[n-1-h].YieldPct) * 100
		ratio := change / typical
		if math.Abs(ratio) < sigma || math.Abs(change) < minBp {
			continue
		}
		if !found || math.Abs(ratio) > math.Abs(best.Ratio) {
			best = bondMove{Rule: ruleJump, Horizon: h, From: history[n-1-h], To: history[n-1], ChangeBp: change, TypicalBp: typical, Ratio: ratio}
			found = true
		}
	}
	return best, found
}

func trendMove(history []finra.DailyYield, days int, sigma, share, minBp float64) (bondMove, bool) {
	n := len(history)
	typical, ok := typicalMove(history, days)
	if !ok {
		return bondMove{}, false
	}
	base := history[n-1-days]
	last := history[n-1]
	net := (last.YieldPct - base.YieldPct) * 100
	if math.Abs(net) < minBp || math.Abs(net)/typical < sigma {
		return bondMove{}, false
	}
	dir := math.Copysign(1, net)

	with := 0
	biggest := 0.0
	for i := n - days; i < n; i++ {
		d := (history[i].YieldPct - history[i-1].YieldPct) * 100 * dir
		if d > 0 {
			with++
		}
		biggest = math.Max(biggest, d)
	}
	if float64(with) < share*float64(days) {
		return bondMove{}, false
	}
	if biggest > maxTrendDayShare*math.Abs(net) {
		return bondMove{}, false
	}

	mid := history[n-1-days/2]
	early := (mid.YieldPct - base.YieldPct) * 100
	late := (last.YieldPct - mid.YieldPct) * 100
	if late*dir <= 0 || late*dir < early*dir {
		return bondMove{}, false
	}

	return bondMove{
		Rule:         ruleTrend,
		Horizon:      days,
		From:         base,
		To:           last,
		ChangeBp:     net,
		TypicalBp:    typical,
		Ratio:        net / typical,
		WithDays:     with,
		EarlyBp:      early,
		LateBp:       late,
		BiggestDayBp: biggest * dir,
	}, true
}

func (c *BondChecker) detect(history []finra.DailyYield) []bondMove {
	var moves []bondMove
	if c.cfg.TrendDays > 0 {
		if m, ok := trendMove(history, c.cfg.TrendDays, c.cfg.TrendSigma, c.cfg.TrendShare, c.cfg.MinMoveBp); ok {
			moves = append(moves, m)
		}
	}
	if m, ok := sharpestMove(history, c.cfg.Sigma, c.cfg.MinMoveBp, c.cfg.MinTrades); ok {
		if len(moves) == 0 || moves[0].direction() == m.direction() {
			moves = append(moves, m)
		}
	}
	return moves
}

func (c *BondChecker) quiet(history []finra.DailyYield) bool {
	n := len(history)
	settle := 2 * max(c.cfg.TrendDays, bondHorizons[len(bondHorizons)-1])
	for _, h := range append([]int{c.cfg.TrendDays, settle}, bondHorizons...) {
		if h < 1 || n-1-h < 0 {
			continue
		}
		if math.Abs(history[n-1].YieldPct-history[n-1-h].YieldPct)*100 >= c.cfg.MinMoveBp {
			return false
		}
	}
	return true
}

func (c *BondChecker) Check(symbol string) {
	bonds, _, ok, err := c.cfg.Store.Bonds(symbol)
	if err != nil {
		log.Printf("alert: loading bonds for %s: %v", symbol, err)
		return
	}
	if !ok {
		return
	}
	now := c.cfg.Now().UTC()
	bond, found := finra.Headline(bonds, now)
	if !found {
		return
	}

	history, err := c.cfg.History(bond, c.cfg.HistoryDays)
	if err != nil {
		log.Printf("alert: loading yield history for %s: %v", symbol, err)
		return
	}
	if len(history) == 0 {
		return
	}
	latest, err := time.Parse(time.DateOnly, history[len(history)-1].Date)
	if err != nil || now.Sub(latest) > maxStaleDays*24*time.Hour {
		return
	}

	sent, err := c.cfg.Store.BondAlertDirection(symbol)
	if err != nil {
		log.Printf("alert: reading bond alert state for %s: %v", symbol, err)
		return
	}

	moves := c.detect(history)
	switch {
	case len(moves) > 0 && sent != moves[0].direction():
		c.send(symbol, bond, moves, history)
	case len(moves) == 0 && sent != "" && c.quiet(history):
		if err := c.cfg.Store.ClearBondAlert(symbol); err != nil {
			log.Printf("alert: re-arming bond alert for %s: %v", symbol, err)
			return
		}
		log.Printf("alert: %s bond yield has settled, alert re-armed", symbol)
	}
}

type bondEmail struct {
	Subject string
	Text    string
	HTML    string
	Chart   []byte
}

func chartWindow(history []finra.DailyYield, m bondMove) []finra.DailyYield {
	n := len(history)
	start := n - 1
	if last, err := time.Parse(time.DateOnly, history[n-1].Date); err == nil {
		cutoff := last.AddDate(0, 0, -chartDays).Format(time.DateOnly)
		for start > 0 && history[start-1].Date >= cutoff {
			start--
		}
	}
	start = min(start, max(0, n-minChartPoints))
	for start > 0 && history[start].Date > m.From.Date {
		start--
	}
	return history[start:]
}

func (c *BondChecker) compose(label string, bond finra.Bond, moves []bondMove, history []finra.DailyYield) bondEmail {
	m := moves[0]
	up := m.ChangeBp > 0
	verb, accent, soft := "fell", "#1e8449", "#e8f6ee"
	if up {
		verb, accent, soft = "rose", "#c0392b", "#fdecea"
	}

	var subject, headline string
	switch m.Rule {
	case ruleTrend:
		trendVerb := "climbing"
		if !up {
			trendVerb = "sliding"
		}
		subject = fmt.Sprintf("%s bond yield %s: %+.0f bp over %s to %.2f%%", symbolOf(label), trendVerb, m.ChangeBp, m.span(), m.To.YieldPct)
		headline = fmt.Sprintf("The yield on %s's %s bond %s from %.2f%% to %.2f%% over %s, and the move is speeding up.",
			label, bond.Label(), verb, m.From.YieldPct, m.To.YieldPct, m.span())
	default:
		jumpVerb := "jumped"
		if !up {
			jumpVerb = "dropped"
		}
		subject = fmt.Sprintf("%s bond yield %s %+.0f bp in %s to %.2f%%", symbolOf(label), jumpVerb, m.ChangeBp, m.span(), m.To.YieldPct)
		headline = fmt.Sprintf("The yield on %s's %s bond %s from %.2f%% to %.2f%% in %s, %.1f times its typical move over that span.",
			label, bond.Label(), jumpVerb, m.From.YieldPct, m.To.YieldPct, m.span(), math.Abs(m.Ratio))
	}

	var reasons []ruleReason
	for _, mv := range moves {
		reasons = append(reasons, c.reason(mv))
	}

	rating := strings.Join(nonEmpty(bond.Moodys, bond.SP), " / ")
	if rating == "" {
		rating = "n/a"
	}
	details := [][2]string{
		{"Bond", bond.Label()},
		{"CUSIP", bond.CUSIP},
		{"Rating (Moody's / S&P)", rating},
		{"Typical move", fmt.Sprintf("%.0f bp over %s, from the last %d days of trades", m.TypicalBp, m.span(), c.cfg.HistoryDays)},
	}

	start := max(0, len(history)-recentDays)
	recent := history[start:]

	var t strings.Builder
	t.WriteString(headline + "\n\n")
	fmt.Fprintf(&t, "Before: %.2f%% on %s\nNow:    %.2f%% on %s (%s)\nChange: %+.0f bp, %.1fx typical\n\n",
		m.From.YieldPct, m.From.Date, m.To.YieldPct, m.To.Date, tradesLabel(m.To.Trades), m.ChangeBp, math.Abs(m.Ratio))
	t.WriteString("Why this alert\n")
	for _, r := range reasons {
		t.WriteString("- " + r.Title + "\n")
		for _, line := range r.Lines {
			t.WriteString("  " + line + "\n")
		}
	}
	t.WriteString("\nBond\n")
	for _, d := range details {
		fmt.Fprintf(&t, "  %s: %s\n", d[0], d[1])
	}
	t.WriteString("\nRecent daily yields (median of the day's trades)\n")
	for i, d := range recent {
		change := ""
		if prev := start + i - 1; prev >= 0 {
			change = fmt.Sprintf("%+5.0f bp", (d.YieldPct-history[prev].YieldPct)*100)
		}
		fmt.Fprintf(&t, "  %s  %.2f%%  %s  %s\n", d.Date, d.YieldPct, change, tradesLabel(d.Trades))
	}
	t.WriteString("\nA rising yield means the bond's price fell. This alert stays quiet until the yield settles, then re-arms.\n")

	e := html.EscapeString
	var h strings.Builder
	h.WriteString(`<!DOCTYPE html><html><body style="margin:0;padding:0;background:#f3f4f6;">`)
	h.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#f3f4f6;"><tr><td align="center" style="padding:24px 12px;">`)
	h.WriteString(`<table role="presentation" width="600" cellpadding="0" cellspacing="0" border="0" style="width:600px;max-width:100%;background:#ffffff;border-radius:8px;font-family:Arial,Helvetica,sans-serif;color:#1f2937;">`)

	fmt.Fprintf(&h, `<tr><td style="padding:0;border-top:4px solid %s;border-radius:8px 8px 0 0;"></td></tr>`, accent)
	fmt.Fprintf(&h, `<tr><td style="padding:20px 28px 4px 28px;font-size:13px;color:#6b7280;">Bond yield alert &middot; %s</td></tr>`, e(label))
	fmt.Fprintf(&h, `<tr><td style="padding:0 28px;font-size:22px;line-height:28px;font-weight:bold;color:#111827;">Yield %s %+.0f bp to %.2f%%</td></tr>`, verb, m.ChangeBp, m.To.YieldPct)
	h.WriteString(`<tr><td style="padding:10px 28px 0 28px;">`)
	for _, r := range reasons {
		fmt.Fprintf(&h, `<span style="display:inline-block;margin:0 6px 4px 0;padding:3px 10px;border-radius:12px;background:%s;color:%s;font-size:12px;font-weight:bold;">%s</span>`, soft, accent, e(r.Badge))
	}
	h.WriteString(`</td></tr>`)
	fmt.Fprintf(&h, `<tr><td style="padding:8px 28px 16px 28px;font-size:14px;line-height:21px;color:#374151;">%s</td></tr>`, e(headline))

	h.WriteString(`<tr><td style="padding:0 28px;"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="border:1px solid #e5e7eb;border-radius:6px;"><tr>`)
	kpi := func(title, value, sub, color string, border bool) {
		style := "padding:12px 14px;width:33%;vertical-align:top;"
		if border {
			style += "border-left:1px solid #e5e7eb;"
		}
		fmt.Fprintf(&h, `<td style="%s"><div style="font-size:11px;text-transform:uppercase;letter-spacing:0.5px;color:#6b7280;">%s</div><div style="font-size:22px;font-weight:bold;color:%s;padding-top:2px;">%s</div><div style="font-size:12px;color:#6b7280;padding-top:2px;">%s</div></td>`,
			style, e(title), color, e(value), e(sub))
	}
	kpi("Before", fmt.Sprintf("%.2f%%", m.From.YieldPct), m.From.Date, "#111827", false)
	kpi("Change", fmt.Sprintf("%+.0f bp", m.ChangeBp), fmt.Sprintf("%.1fx typical, %s", math.Abs(m.Ratio), m.span()), accent, true)
	kpi("Now", fmt.Sprintf("%.2f%%", m.To.YieldPct), m.To.Date+", "+tradesLabel(m.To.Trades), "#111827", true)
	h.WriteString(`</tr></table></td></tr>`)

	chart, err := bondChartPNG(chartWindow(history, m), m)
	if err != nil {
		log.Printf("alert: drawing bond chart: %v", err)
		chart = nil
	}
	if chart != nil {
		h.WriteString(`<tr><td style="padding:20px 28px 0 28px;font-size:13px;font-weight:bold;color:#111827;">Daily yield, last month</td></tr>`)
		fmt.Fprintf(&h, `<tr><td style="padding:8px 28px 0 28px;"><img src="cid:%s" width="544" alt="Daily yield chart for the last month" style="display:block;width:100%%;max-width:544px;height:auto;border:0;"></td></tr>`, bondChartCID)
		fmt.Fprintf(&h, `<tr><td style="padding:6px 28px 0 28px;font-size:12px;color:#6b7280;">Shaded: the move. Dashed line: the yield before it (%.2f%%). Large dot: the latest day (%.2f%%).</td></tr>`, m.From.YieldPct, m.To.YieldPct)
	}

	h.WriteString(`<tr><td style="padding:22px 28px 6px 28px;font-size:13px;font-weight:bold;color:#111827;">Why this alert</td></tr>`)
	for _, r := range reasons {
		fmt.Fprintf(&h, `<tr><td style="padding:4px 28px;"><div style="border-left:3px solid %s;padding:4px 0 4px 12px;"><div style="font-size:14px;font-weight:bold;color:#111827;">%s</div>`, accent, e(r.Title))
		for _, line := range r.Lines {
			fmt.Fprintf(&h, `<div style="font-size:13px;line-height:19px;color:#4b5563;">%s</div>`, e(line))
		}
		h.WriteString(`</div></td></tr>`)
	}

	h.WriteString(`<tr><td style="padding:20px 28px 0 28px;font-size:13px;font-weight:bold;color:#111827;">Recent daily yields</td></tr>`)
	h.WriteString(`<tr><td style="padding:8px 28px 0 28px;"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="font-size:13px;border-collapse:collapse;">`)
	h.WriteString(`<tr style="color:#6b7280;font-size:11px;text-transform:uppercase;"><td style="padding:4px 6px;border-bottom:1px solid #e5e7eb;">Date</td><td align="right" style="padding:4px 6px;border-bottom:1px solid #e5e7eb;">Yield</td><td align="right" style="padding:4px 6px;border-bottom:1px solid #e5e7eb;">Change</td><td align="right" style="padding:4px 6px;border-bottom:1px solid #e5e7eb;">Trades</td></tr>`)
	for i := len(recent) - 1; i >= 0; i-- {
		d := recent[i]
		bg := "#ffffff"
		if d.Date > m.From.Date {
			bg = soft
		}
		change, changeColor := "", "#6b7280"
		if prev := start + i - 1; prev >= 0 {
			bp := (d.YieldPct - history[prev].YieldPct) * 100
			change = fmt.Sprintf("%+.0f bp", bp)
			switch {
			case bp >= 0.5:
				changeColor = "#c0392b"
			case bp <= -0.5:
				changeColor = "#1e8449"
			}
		}
		fmt.Fprintf(&h, `<tr style="background:%s;"><td style="padding:5px 6px;border-bottom:1px solid #f3f4f6;">%s</td><td align="right" style="padding:5px 6px;border-bottom:1px solid #f3f4f6;font-weight:bold;">%.2f%%</td><td align="right" style="padding:5px 6px;border-bottom:1px solid #f3f4f6;color:%s;">%s</td><td align="right" style="padding:5px 6px;border-bottom:1px solid #f3f4f6;color:#6b7280;">%d</td></tr>`,
			bg, e(d.Date), d.YieldPct, changeColor, e(change), d.Trades)
	}
	h.WriteString(`</table></td></tr>`)

	h.WriteString(`<tr><td style="padding:20px 28px 0 28px;font-size:13px;font-weight:bold;color:#111827;">Bond</td></tr>`)
	h.WriteString(`<tr><td style="padding:8px 28px 0 28px;"><table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="font-size:13px;">`)
	for _, d := range details {
		fmt.Fprintf(&h, `<tr><td style="padding:3px 0;color:#6b7280;width:180px;vertical-align:top;">%s</td><td style="padding:3px 0;color:#111827;">%s</td></tr>`, e(d[0]), e(d[1]))
	}
	h.WriteString(`</table></td></tr>`)

	h.WriteString(`<tr><td style="padding:22px 28px 24px 28px;font-size:12px;line-height:18px;color:#9ca3af;">Daily yields are the median of each day's FINRA TRACE trades. A rising yield means the bond's price fell. This alert stays quiet until the yield settles, then re-arms.</td></tr>`)
	h.WriteString(`</table></td></tr></table></body></html>`)

	return bondEmail{Subject: subject, Text: t.String(), HTML: h.String(), Chart: chart}
}

type ruleReason struct {
	Badge string
	Title string
	Lines []string
}

func (c *BondChecker) reason(m bondMove) ruleReason {
	switch m.Rule {
	case ruleTrend:
		way := "rose"
		if m.ChangeBp < 0 {
			way = "fell"
		}
		return ruleReason{
			Badge: "Building trend",
			Title: fmt.Sprintf("Building trend: %+.0f bp over %s", m.ChangeBp, m.span()),
			Lines: []string{
				fmt.Sprintf("The yield %s on %d of the last %d trading days (the rule needs %.0f%%).", way, m.WithDays, m.Horizon, c.cfg.TrendShare*100),
				fmt.Sprintf("The pace picked up: %+.0f bp in the first half of the window, %+.0f bp in the second.", m.EarlyBp, m.LateBp),
				fmt.Sprintf("The move is %.1fx its typical move of %.0f bp over %s (the rule needs %.1fx and %.0f bp).", math.Abs(m.Ratio), m.TypicalBp, m.span(), c.cfg.TrendSigma, c.cfg.MinMoveBp),
				fmt.Sprintf("It is spread over several days: the largest single day was %+.0f bp, under half of the total.", m.BiggestDayBp),
			},
		}
	default:
		return ruleReason{
			Badge: "Sharp jump",
			Title: fmt.Sprintf("Sharp jump: %+.0f bp in %s", m.ChangeBp, m.span()),
			Lines: []string{
				fmt.Sprintf("The move is %.1fx its typical move of %.0f bp over %s (the rule needs %.1fx and %.0f bp).", math.Abs(m.Ratio), m.TypicalBp, m.span(), c.cfg.Sigma, c.cfg.MinMoveBp),
				fmt.Sprintf("The new level on %s is the median of %s (the rule needs at least %d).", m.To.Date, tradesLabel(m.To.Trades), c.cfg.MinTrades),
			},
		}
	}
}

const bondChartCID = "bond-yield-chart@supplydemand"

func (c *BondChecker) send(symbol string, bond finra.Bond, moves []bondMove, history []finra.DailyYield) {
	name, err := c.cfg.Store.SymbolName(symbol)
	if err != nil {
		log.Printf("alert: looking up name for %s: %v", symbol, err)
	}
	label := symbol
	if name != "" {
		label = fmt.Sprintf("%s (%s)", symbol, name)
	}

	m := moves[0]
	email := c.compose(label, bond, moves, history)
	msg := mail.Message{
		To:      c.cfg.To,
		CC:      c.cfg.CC,
		BCC:     c.cfg.BCC,
		Subject: email.Subject,
		Text:    email.Text,
		HTML:    email.HTML,
	}
	if email.Chart != nil {
		msg.Inline = []mail.Inline{{ContentID: bondChartCID, ContentType: "image/png", Filename: "yield-chart.png", Data: email.Chart}}
	}
	if err := c.cfg.Mailer.Send(msg); err != nil {
		log.Printf("alert: could not email bond alert for %s: %v", symbol, err)
		return
	}
	if err := c.cfg.Store.MarkBondAlert(symbol, m.direction()); err != nil {
		log.Printf("alert: emailed %s but could not record it, it may be sent again: %v", symbol, err)
		return
	}
	log.Printf("alert: emailed bond yield %s alert for %s: %+.0f bp in %s", m.Rule, symbol, m.ChangeBp, m.span())
}

func symbolOf(label string) string {
	if i := strings.Index(label, " ("); i > 0 {
		return label[:i]
	}
	return label
}

func tradesLabel(n int) string {
	if n == 1 {
		return "1 trade"
	}
	return fmt.Sprintf("%d trades", n)
}

func nonEmpty(values ...string) []string {
	var out []string
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
