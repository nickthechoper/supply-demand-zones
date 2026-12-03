package alert

import (
	"testing"
	"time"

	"supplydemand/internal/openinsider"
	"supplydemand/internal/rsi"
	"supplydemand/internal/yahoo"
)

func longSetupBars(t *testing.T, p rsi.Params) []yahoo.Bar {
	var steps []float64
	for i := 0; i < 40; i++ {
		steps = append(steps, []float64{0.01, -0.01}[i%2])
	}
	for i := 0; i < 12; i++ {
		steps = append(steps, -0.03)
	}
	steps = append(steps, 0.04, 0.03, 0.02, 0.02)
	start := time.Date(2026, 1, 1, 14, 30, 0, 0, time.UTC)
	price := 100.0
	var closes []float64
	var bars []yahoo.Bar
	for i, s := range append([]float64{0}, steps...) {
		price *= 1 + s
		closes = append(closes, price)
		bars = append(bars, yahoo.Bar{Time: start.AddDate(0, 0, i), Open: price, High: price, Low: price, Close: price, Volume: 1})
		if rsi.Evaluate(closes, p).Side == rsi.Long {
			return bars
		}
	}
	t.Fatal("pattern never produced a LONG")
	return nil
}

func TestStockRSIAlertsOnANewLong(t *testing.T) {
	st := openStore(t)
	p := rsi.DefaultParams()
	p.Window = 3
	bars := longSetupBars(t, p)
	last := bars[len(bars)-1].Time
	m := &fakeMailer{}
	c := NewStocks(StocksConfig{Store: st, Mailer: m, To: []string{"a@example.com"}, Params: p, Now: func() time.Time { return last.Add(8 * time.Hour) }})

	if err := st.UpsertBars("ABC", bars[:len(bars)-1]); err != nil {
		t.Fatal(err)
	}
	c.CheckRSI("ABC")
	if len(m.subjects) != 0 {
		t.Fatalf("the first look should only record state: %v", m.subjects)
	}

	if err := st.UpsertBars("ABC", bars); err != nil {
		t.Fatal(err)
	}
	c.CheckRSI("ABC")
	c.CheckRSI("ABC")
	if len(m.subjects) != 1 {
		t.Fatalf("want one LONG email, got %v", m.subjects)
	}
}

func TestInsiderClusterAlertsOncePerFiling(t *testing.T) {
	st := openStore(t)
	now := time.Date(2026, 3, 10, 18, 0, 0, 0, time.UTC)
	v := 250000.0
	trades := []openinsider.Trade{
		{Code: "P", Insider: "Ann", FilingDate: "2026-02-20", Value: &v},
		{Code: "P", Insider: "Bob", FilingDate: "2026-03-09", Value: &v},
	}
	if err := st.SetInsiderTrades("ABC", trades); err != nil {
		t.Fatal(err)
	}
	m := &fakeMailer{}
	c := NewStocks(StocksConfig{Store: st, Mailer: m, To: []string{"a@example.com"}, Now: func() time.Time { return now }})
	c.CheckInsider("ABC")
	c.CheckInsider("ABC")
	if len(m.subjects) != 1 || m.subjects[0] != "Insider cluster buy: ABC (2 buyers, $500K)" {
		t.Fatalf("got %v", m.subjects)
	}

	now = now.AddDate(0, 0, 5)
	if err := st.SetInsiderTrades("XYZ", trades); err != nil {
		t.Fatal(err)
	}
	c.CheckInsider("XYZ")
	if len(m.subjects) != 1 {
		t.Fatalf("a stale cluster should stay quiet: %v", m.subjects)
	}
}
