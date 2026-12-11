package alert

import (
	"strings"
	"testing"
	"time"

	"supplydemand/internal/mail"
)

type memPositions map[string][2]bool

func (m memPositions) PositionAlert(key string) (bool, bool, error) {
	v := m[key]
	return v[0], v[1], nil
}

func (m memPositions) SetPositionAlert(key string, opened, sold bool) error {
	m[key] = [2]bool{opened, sold}
	return nil
}

type memMailer struct{ sent []mail.Message }

func (m *memMailer) Send(msg mail.Message) error {
	m.sent = append(m.sent, msg)
	return nil
}

func TestPositionEmails(t *testing.T) {
	now := time.Date(2026, 12, 11, 22, 0, 0, 0, time.UTC)
	fresh := Position{Market: "stocks", Asset: "NOW", Signal: "demand", EntryClose: now.Add(-time.Hour), EntryPrice: 80.98, Price: 80.98, ExitAt: now.Add(28 * 24 * time.Hour), Samples: 595, TargetPct: 3.1, WinRate: 60}
	old := Position{Market: "stocks", Asset: "FIG", Signal: "demand", EntryClose: now.Add(-10 * 24 * time.Hour), EntryPrice: 15.9, ExitAt: now.Add(5 * time.Hour)}
	store := memPositions{}
	m := &memMailer{}
	c := NewPositions(PositionsConfig{Store: store, Mailer: m, To: []string{"a@example.com"}, Now: func() time.Time { return now }})

	c.Check([]Position{fresh, old})
	if len(m.sent) != 2 || !strings.HasPrefix(m.sent[0].Subject, "Opened: Deep demand NOW") || !strings.HasPrefix(m.sent[1].Subject, "Sell today: Deep demand FIG") {
		t.Fatalf("first check sent %d: %+v", len(m.sent), m.sent)
	}
	c.Check([]Position{fresh, old})
	if len(m.sent) != 2 {
		t.Fatalf("repeat check sent again: %d", len(m.sent))
	}

	now = fresh.ExitAt.Add(-7 * time.Hour)
	fresh.Price, fresh.ReturnPct = 84, 3.73
	c.Check([]Position{fresh, old})
	if len(m.sent) != 3 || !strings.HasPrefix(m.sent[2].Subject, "Sell today: Deep demand NOW, +3.73%") {
		t.Fatalf("sell check: %d %+v", len(m.sent), m.sent[len(m.sent)-1].Subject)
	}
	c.Check([]Position{fresh, old})
	if len(m.sent) != 3 {
		t.Fatalf("sell reminder repeated: %d", len(m.sent))
	}
	if v := store[old.Key()]; !v[0] || !v[1] {
		t.Fatalf("old position state %v", v)
	}
}

func TestPositionEmailsSkipStaleOnFirstRun(t *testing.T) {
	now := time.Date(2026, 12, 11, 22, 0, 0, 0, time.UTC)
	held := Position{Market: "stocks", Asset: "GIS", Signal: "demand", EntryClose: now.Add(-10 * 24 * time.Hour), ExitAt: now.Add(15 * 24 * time.Hour)}
	expired := Position{Market: "stocks", Asset: "BURL", Signal: "rsi", EntryClose: now.Add(-40 * 24 * time.Hour), ExitAt: now.Add(-6 * 24 * time.Hour)}
	m := &memMailer{}
	c := NewPositions(PositionsConfig{Store: memPositions{}, Mailer: m, Now: func() time.Time { return now }})
	c.Check([]Position{held, expired})
	if len(m.sent) != 0 {
		t.Fatalf("sent %d on first run", len(m.sent))
	}
	now = held.ExitAt.Add(-time.Hour)
	c.Check([]Position{held, expired})
	if len(m.sent) != 1 || !strings.HasPrefix(m.sent[0].Subject, "Sell today: Deep demand GIS") {
		t.Fatalf("sell for held position: %+v", m.sent)
	}
}
