package alert

import (
	"fmt"
	"html"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"supplydemand/internal/mail"
)

type Mailer interface {
	Send(mail.Message) error
}

type Position struct {
	Market     string
	Asset      string
	Title      string
	Signal     string
	Reason     string
	EntryClose time.Time
	EntryPrice float64
	Price      float64
	ReturnPct  float64
	Hold       int
	HoldLabel  string
	ExitAt     time.Time
	TargetPct  float64
	MedianPct  float64
	WinRate    float64
	Samples    int
}

func (p Position) Key() string {
	return fmt.Sprintf("%s|%s|%s|%d", p.Market, p.Asset, p.Signal, p.EntryClose.Unix())
}

type PositionStore interface {
	PositionAlert(key string) (opened, sold bool, err error)
	SetPositionAlert(key string, opened, sold bool) error
}

type PositionsConfig struct {
	Store        PositionStore
	Mailer       Mailer
	To           []string
	CC           []string
	BCC          []string
	DashboardURL string
	Fresh        time.Duration
	SellLead     time.Duration
	Now          func() time.Time
}

type PositionsChecker struct {
	cfg PositionsConfig
}

var positionSignalNames = map[string]string{
	"rsi":    "RSI LONG",
	"demand": "Deep demand",
}

func NewPositions(cfg PositionsConfig) *PositionsChecker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Fresh <= 0 {
		cfg.Fresh = 4 * 24 * time.Hour
	}
	if cfg.SellLead <= 0 {
		cfg.SellLead = 8 * time.Hour
	}
	return &PositionsChecker{cfg: cfg}
}

func signalName(s string) string {
	if n, ok := positionSignalNames[s]; ok {
		return n
	}
	return s
}

func (c *PositionsChecker) Check(positions []Position) {
	now := c.cfg.Now()
	for _, p := range positions {
		key := p.Key()
		opened, sold, err := c.cfg.Store.PositionAlert(key)
		if err != nil {
			log.Printf("alert: reading position alert state for %s: %v", key, err)
			continue
		}
		if !opened {
			if now.Sub(p.EntryClose) <= c.cfg.Fresh {
				if err := c.sendOpened(p); err != nil {
					log.Printf("alert: could not email opened position %s: %v", key, err)
					continue
				}
				log.Printf("alert: emailed opened position %s", key)
			}
			opened = true
			if err := c.cfg.Store.SetPositionAlert(key, true, false); err != nil {
				log.Printf("alert: saving position alert state for %s: %v", key, err)
				continue
			}
		}
		if sold || now.Before(p.ExitAt.Add(-c.cfg.SellLead)) {
			continue
		}
		if now.After(p.ExitAt.Add(c.cfg.Fresh)) {
			if err := c.cfg.Store.SetPositionAlert(key, true, true); err != nil {
				log.Printf("alert: saving position alert state for %s: %v", key, err)
			}
			continue
		}
		{
			if err := c.sendSell(p); err != nil {
				log.Printf("alert: could not email sell reminder %s: %v", key, err)
				continue
			}
			log.Printf("alert: emailed sell reminder %s", key)
			if err := c.cfg.Store.SetPositionAlert(key, true, true); err != nil {
				log.Printf("alert: saving position alert state for %s: %v", key, err)
			}
		}
	}
}

func (c *PositionsChecker) label(p Position) string {
	if p.Title == "" {
		return p.Asset
	}
	return fmt.Sprintf("%s (%s)", p.Asset, p.Title)
}

func (p Position) backtestRow() [2]string {
	if p.Samples == 0 {
		return [2]string{"Backtest", "no closed trades yet"}
	}
	return [2]string{"Backtest", fmt.Sprintf("avg %s, median %s, %.0f%% won, over %d trades", pct(p.TargetPct), pct(p.MedianPct), p.WinRate, p.Samples)}
}

func price(v float64) string {
	if v < 1 {
		return strconv.FormatFloat(v, 'f', 4, 64)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func pct(v float64) string {
	if math.IsNaN(v) {
		return "-"
	}
	return fmt.Sprintf("%+.2f%%", v)
}

func day(t time.Time) string {
	return t.UTC().Format("Mon 2 Jan 2006")
}

func (c *PositionsChecker) sendOpened(p Position) error {
	name := signalName(p.Signal)
	subject := fmt.Sprintf("Opened: %s %s at %s, sell %s", name, p.Asset, price(p.EntryPrice), p.ExitAt.UTC().Format("Mon 2 Jan"))
	headline := fmt.Sprintf("%s closed at %s with a %s signal. Following the backtested method, this opens a position to hold for %s.", c.label(p), price(p.EntryPrice), name, p.HoldLabel)
	rows := [][2]string{
		{"Signal", name},
		{"Why", p.Reason},
		{"Entry", fmt.Sprintf("%s at the close of %s", price(p.EntryPrice), day(p.EntryClose))},
		{"Sell", fmt.Sprintf("at the close of %s", day(p.ExitAt))},
		p.backtestRow(),
	}
	if p.Price > 0 && p.Price != p.EntryPrice {
		rows = append(rows, [2]string{"Latest price", fmt.Sprintf("%s (%s)", price(p.Price), pct(p.ReturnPct))})
	}
	return c.send(subject, headline, rows)
}

func (c *PositionsChecker) sendSell(p Position) error {
	name := signalName(p.Signal)
	subject := fmt.Sprintf("Sell today: %s %s, %s so far", name, p.Asset, pct(p.ReturnPct))
	headline := fmt.Sprintf("The %s position in %s has been held for %s. The method sells it at the close of %s.", name, c.label(p), p.HoldLabel, day(p.ExitAt))
	rows := [][2]string{
		{"Entry", fmt.Sprintf("%s at the close of %s", price(p.EntryPrice), day(p.EntryClose))},
		{"Latest price", price(p.Price)},
		{"Return so far", pct(p.ReturnPct)},
		p.backtestRow(),
	}
	return c.send(subject, headline, rows)
}

func (c *PositionsChecker) send(subject, headline string, rows [][2]string) error {
	var text, page strings.Builder
	text.WriteString(headline + "\n\n")
	page.WriteString("<p>" + html.EscapeString(headline) + "</p><table cellpadding=\"4\">")
	for _, r := range rows {
		text.WriteString(r[0] + ": " + r[1] + "\n")
		page.WriteString("<tr><td><b>" + html.EscapeString(r[0]) + "</b></td><td>" + html.EscapeString(r[1]) + "</td></tr>")
	}
	page.WriteString("</table>")
	f := "The method sells at the close when the hold ends; there is no profit target or stop. Research tool, not financial advice."
	if c.cfg.DashboardURL != "" {
		f += " Running positions: " + c.cfg.DashboardURL
	}
	text.WriteString("\n" + f)
	page.WriteString("<p style=\"color:#777\">" + html.EscapeString(f) + "</p>")
	return c.cfg.Mailer.Send(mail.Message{
		To:      c.cfg.To,
		CC:      c.cfg.CC,
		BCC:     c.cfg.BCC,
		Subject: subject,
		Text:    text.String(),
		HTML:    page.String(),
	})
}
