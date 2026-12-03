package alert

import (
	"fmt"
	"html"
	"log"
	"math"
	"strings"
	"time"

	"supplydemand/internal/mail"
	"supplydemand/internal/perps"
	"supplydemand/internal/rsi"
	"supplydemand/internal/store"
)

type PerpsConfig struct {
	Store        *store.Store
	Mailer       Mailer
	To           []string
	CC           []string
	BCC          []string
	Watch        bool
	Shorts       bool
	Hold         time.Duration
	DashboardURL string
	Now          func() time.Time
}

type PerpsChecker struct {
	cfg PerpsConfig
}

func NewPerps(cfg PerpsConfig) *PerpsChecker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &PerpsChecker{cfg: cfg}
}

func (c *PerpsChecker) alerts(side rsi.Side) bool {
	switch side {
	case rsi.Long:
		return true
	case rsi.Short:
		return c.cfg.Shorts
	case rsi.WatchLong:
		return c.cfg.Watch
	case rsi.WatchShort:
		return c.cfg.Watch && c.cfg.Shorts
	}
	return false
}

type perpHit struct {
	asset perps.Asset
	key   string
}

func (c *PerpsChecker) Check(snap perps.Snapshot) {
	var hits []perpHit
	for _, a := range snap.Assets {
		if a.Err != "" || a.Closed.Side == rsi.Insufficient || a.Closed.Side == "" {
			continue
		}
		key := "perp:" + a.Name()
		prev, err := c.cfg.Store.PerpAlertSide(key)
		if err != nil {
			log.Printf("alert: reading perp alert state for %s: %v", a.Name(), err)
			continue
		}
		side := string(a.Closed.Side)
		if side == prev {
			continue
		}
		if c.alerts(a.Closed.Side) && !c.holding(a.Name()) {
			hits = append(hits, perpHit{asset: a, key: key})
			continue
		}
		if err := c.cfg.Store.SetPerpAlertSide(key, side); err != nil {
			log.Printf("alert: saving perp state for %s: %v", a.Name(), err)
		}
	}
	if len(hits) == 0 {
		return
	}
	if err := c.send(hits); err != nil {
		log.Printf("alert: could not email perps alert: %v", err)
		return
	}
	for _, h := range hits {
		if err := c.cfg.Store.SetPerpAlertSide(h.key, string(h.asset.Closed.Side)); err != nil {
			log.Printf("alert: emailed %s but could not record it, it may be sent again: %v", h.asset.Name(), err)
		}
		if err := c.cfg.Store.SetPerpAlertSide(emailKey(h.asset.Name()), string(h.asset.Closed.Side)); err != nil {
			log.Printf("alert: recording email time for %s: %v", h.asset.Name(), err)
		}
	}
	log.Printf("alert: emailed perps alert for %d assets", len(hits))
}

func emailKey(name string) string {
	return "perp-email:" + name
}

func (c *PerpsChecker) holding(name string) bool {
	if c.cfg.Hold <= 0 {
		return false
	}
	_, sentAt, err := c.cfg.Store.PerpAlert(emailKey(name))
	if err != nil {
		log.Printf("alert: reading last perps email for %s: %v", name, err)
		return false
	}
	return !sentAt.IsZero() && c.cfg.Now().Sub(sentAt) < c.cfg.Hold
}

func SideLabel(s rsi.Side) string {
	switch s {
	case rsi.Long:
		return "LONG"
	case rsi.Short:
		return "SHORT"
	case rsi.WatchLong:
		return "Oversold, wait for turn"
	case rsi.WatchShort:
		return "Overbought, wait for turn"
	case rsi.LeanLong:
		return "Lean long"
	case rsi.LeanShort:
		return "Lean short"
	case rsi.Insufficient:
		return "Not enough data"
	}
	return "Neutral"
}

func pct(v float64) string {
	if math.IsNaN(v) {
		return "-"
	}
	return fmt.Sprintf("%+.2f%%", v)
}

func (c *PerpsChecker) send(hits []perpHit) error {
	var names []string
	for _, h := range hits {
		names = append(names, fmt.Sprintf("%s %s", SideLabel(h.asset.Closed.Side), h.asset.Name()))
	}
	subject := "Perps 4h: " + strings.Join(names, ", ")
	if len(subject) > 150 {
		subject = fmt.Sprintf("Perps 4h: %d new signals", len(hits))
	}

	var text strings.Builder
	var page strings.Builder
	page.WriteString(`<table cellpadding="5" style="border-collapse:collapse"><tr><th align="left">Asset</th><th align="left">Signal</th><th>Price</th><th>RSI</th><th>RSI MA</th><th>RSI - MA</th><th>4h</th><th>24h</th><th>7d</th><th align="left">Why</th></tr>`)
	for _, h := range hits {
		a, s := h.asset, h.asset.Closed
		fmt.Fprintf(&text, "%s: %s at %g\n  RSI %.1f, MA %.1f, diff %+.1f | 4h %s, 24h %s, 7d %s\n  %s\n\n",
			a.Name(), SideLabel(s.Side), a.Price, s.RSI, s.RSIMA, s.Diff, pct(s.Moves[0]), pct(s.Moves[1]), pct(s.Moves[2]), s.Reason)
		color := "#555"
		switch s.Side {
		case rsi.Long:
			color = "#0a8f6a"
		case rsi.Short:
			color = "#c0392b"
		}
		fmt.Fprintf(&page, `<tr><td><b>%s</b></td><td style="color:%s"><b>%s</b></td><td align="right">%g</td><td align="right">%.1f</td><td align="right">%.1f</td><td align="right">%+.1f</td><td align="right">%s</td><td align="right">%s</td><td align="right">%s</td><td>%s</td></tr>`,
			html.EscapeString(a.Name()), color, html.EscapeString(SideLabel(s.Side)), a.Price, s.RSI, s.RSIMA, s.Diff, pct(s.Moves[0]), pct(s.Moves[1]), pct(s.Moves[2]), html.EscapeString(s.Reason))
	}
	page.WriteString("</table>")
	footer := "Signals use closed 4h candles from Polymarket perps."
	if c.cfg.Hold > 0 {
		footer += fmt.Sprintf(" Backtests favoured holding about %s; no new alert for the same perp within that time.", strings.TrimSuffix(c.cfg.Hold.String(), "0m0s"))
	}
	footer += " Research tool, not financial advice."
	if c.cfg.DashboardURL != "" {
		footer += " Dashboard: " + c.cfg.DashboardURL
	}
	text.WriteString(footer)
	page.WriteString("<p style=\"color:#777\">" + html.EscapeString(footer) + "</p>")

	return c.cfg.Mailer.Send(mail.Message{
		To:      c.cfg.To,
		CC:      c.cfg.CC,
		BCC:     c.cfg.BCC,
		Subject: subject,
		Text:    text.String(),
		HTML:    page.String(),
	})
}
