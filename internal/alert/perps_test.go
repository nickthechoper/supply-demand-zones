package alert

import (
	"path/filepath"
	"testing"

	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/store"
)

func perpSnap(sides ...rsi.Side) perps.Snapshot {
	var snap perps.Snapshot
	for i, s := range sides {
		a := perps.Asset{Instrument: perps.Instrument{ID: i + 1, Symbol: []string{"BTC-USD", "ETH-USD", "SOL-USD"}[i]}}
		a.Closed = rsi.Signal{Side: s, RSI: 20, RSIMA: 18, Diff: 2}
		snap.Assets = append(snap.Assets, a)
	}
	return snap
}

func TestPerpsAlertsOncePerSetup(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &fakeMailer{}
	c := NewPerps(PerpsConfig{Store: st, Mailer: m, To: []string{"a@example.com"}})

	c.Check(perpSnap(rsi.Long, rsi.Neutral, rsi.Short))
	if len(m.subjects) != 1 || m.subjects[0] != "Perps 4h: LONG BTC, SHORT SOL" {
		t.Fatalf("first check: %v", m.subjects)
	}

	c.Check(perpSnap(rsi.Long, rsi.Neutral, rsi.Short))
	if len(m.subjects) != 1 {
		t.Fatalf("repeat setup should stay quiet: %v", m.subjects)
	}

	c.Check(perpSnap(rsi.Neutral, rsi.WatchLong, rsi.Short))
	if len(m.subjects) != 1 {
		t.Fatalf("watch states should not email by default: %v", m.subjects)
	}

	c.Check(perpSnap(rsi.Long, rsi.Long, rsi.Short))
	if len(m.subjects) != 2 || m.subjects[1] != "Perps 4h: LONG BTC, LONG ETH" {
		t.Fatalf("re-armed setups should email again: %v", m.subjects)
	}
}
