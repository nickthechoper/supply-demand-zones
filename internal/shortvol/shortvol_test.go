package shortvol

import (
	"math"
	"strings"
	"testing"
	"time"
)

const sample = `Date|Symbol|ShortVolume|ShortExemptVolume|TotalVolume|Market
20261203|BF/B|1640904.3125|2900|2509115.869657|B,Q,N
20261203|GRAB|15255016.758236|50218|33507134.333593|B,Q,N
20261203|MCD|392137.152843|3157|1241022.472332|B,Q,N
20261203|ZYN|188455|32138|395776.416287|Q,N
12365
`

func TestParseKeepsOnlyRequestedSymbols(t *testing.T) {
	rows, err := Parse(strings.NewReader(sample), []string{"MCD", "BF-B", "NOPE"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %v", len(rows), rows)
	}
	mcd := rows["MCD"]
	if mcd.Date != "2026-12-03" || mcd.Exempt != 3157 {
		t.Fatalf("unexpected MCD row %+v", mcd)
	}
	if got := mcd.Pct(); math.Abs(got-31.598) > 0.01 {
		t.Fatalf("MCD short pct = %.3f", got)
	}
	if _, ok := rows["BF-B"]; !ok {
		t.Fatal("class share BF-B should map to FINRA's BF/B")
	}
}

func TestParseRejectsUnexpectedFile(t *testing.T) {
	if _, err := Parse(strings.NewReader("<html>denied</html>"), []string{"MCD"}); err == nil {
		t.Fatal("expected an error for a non-FINRA body")
	}
}

func TestSummarizeBaselineExcludesLastDay(t *testing.T) {
	var days []Day
	for i := 0; i < Baseline; i++ {
		days = append(days, Day{Date: "d", Short: 40, Total: 100})
	}
	days = append(days, Day{Date: "last", Short: 70, Total: 100})
	sum, ok := Summarize(days)
	if !ok || sum.Date != "last" || sum.ShortPct != 70 {
		t.Fatalf("unexpected summary %+v", sum)
	}
	if sum.BaselinePct == nil || *sum.BaselinePct != 40 || *sum.SpikePts != 30 {
		t.Fatalf("baseline/spike = %v/%v, want 40/30", sum.BaselinePct, sum.SpikePts)
	}

	short, _ := Summarize(days[:5])
	if short.BaselinePct != nil {
		t.Fatal("baseline needs a full window")
	}
}

func TestWeekdaysBackSkipsWeekends(t *testing.T) {
	days := WeekdaysBack(time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC), 3)
	var got []string
	for _, d := range days {
		got = append(got, d.Format(time.DateOnly))
	}
	if strings.Join(got, ",") != "2026-12-07,2026-12-04" {
		t.Fatalf("got %v", got)
	}
}
