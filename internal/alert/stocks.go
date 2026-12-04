package alert

import (
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"supplydemand/internal/mail"
	"supplydemand/internal/rsi"
	"supplydemand/internal/setups"
	"supplydemand/internal/store"
)

const (
	stockAlertBars = 300
	stockFreshBars = 5 * 24 * time.Hour
)

type StocksConfig struct {
	Store        *store.Store
	Mailer       Mailer
	To           []string
	CC           []string
	BCC          []string
	Params       rsi.Params
	HoldDays     int
	DashboardURL string
	Now          func() time.Time
}

type StocksChecker struct {
	cfg StocksConfig
}

func NewStocks(cfg StocksConfig) *StocksChecker {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &StocksChecker{cfg: cfg}
}

func (c *StocksChecker) CheckRSI(symbol string) {
	bars, err := c.cfg.Store.LatestBars(symbol, stockAlertBars)
	if err != nil {
		log.Printf("alert: loading bars for %s: %v", symbol, err)
		return
	}
	now := c.cfg.Now()
	series, closed := setups.StockSignal(bars, c.cfg.Params, now)
	sig := series.Closed
	if closed == 0 || sig.Side == rsi.Insufficient || sig.Side == "" {
		return
	}
	key := "stock:" + symbol
	prev, err := c.cfg.Store.PerpAlertSide(key)
	if err != nil {
		log.Printf("alert: reading stock alert state for %s: %v", symbol, err)
		return
	}
	side := string(sig.Side)
	if side == prev {
		return
	}
	fresh := now.Sub(bars[closed-1].Time) < stockFreshBars
	if prev != "" && sig.Side == rsi.Long && fresh {
		if err := c.sendRSI(symbol, bars[closed-1].Close, sig); err != nil {
			log.Printf("alert: could not email stock RSI alert for %s: %v", symbol, err)
			return
		}
		log.Printf("alert: emailed stock RSI LONG for %s", symbol)
	}
	if err := c.cfg.Store.SetPerpAlertSide(key, side); err != nil {
		log.Printf("alert: saving stock alert state for %s: %v", symbol, err)
	}
}

func (c *StocksChecker) label(symbol string) string {
	name, err := c.cfg.Store.SymbolName(symbol)
	if err != nil || name == "" {
		return symbol
	}
	return fmt.Sprintf("%s (%s)", symbol, name)
}

func (c *StocksChecker) footer() string {
	f := ""
	if c.cfg.HoldDays > 0 {
		f = fmt.Sprintf("Backtests favoured holding about %d trading days. ", c.cfg.HoldDays)
	}
	f += "Research tool, not financial advice."
	if c.cfg.DashboardURL != "" {
		f += " Dashboard: " + c.cfg.DashboardURL
	}
	return f
}

func (c *StocksChecker) sendRSI(symbol string, price float64, s rsi.Signal) error {
	label := c.label(symbol)
	headline := fmt.Sprintf("%s closed at %g with a daily RSI LONG setup.", label, price)
	rows := [][2]string{
		{"RSI", fmt.Sprintf("%.1f", s.RSI)},
		{"RSI MA", fmt.Sprintf("%.1f", s.RSIMA)},
		{"RSI - MA", fmt.Sprintf("%+.1f", s.Diff)},
		{"1d / 5d / 1m", fmt.Sprintf("%s / %s / %s", pct(s.Moves[0]), pct(s.Moves[1]), pct(s.Moves[2]))},
		{"Why", s.Reason},
	}
	return c.send(fmt.Sprintf("Stock RSI: LONG %s at %g", symbol, price), headline, rows)
}

func (c *StocksChecker) send(subject, headline string, rows [][2]string) error {
	var text, page strings.Builder
	text.WriteString(headline + "\n\n")
	page.WriteString("<p>" + html.EscapeString(headline) + "</p><table cellpadding=\"4\">")
	for _, r := range rows {
		text.WriteString(r[0] + ": " + r[1] + "\n")
		page.WriteString("<tr><td><b>" + html.EscapeString(r[0]) + "</b></td><td>" + html.EscapeString(r[1]) + "</td></tr>")
	}
	page.WriteString("</table>")
	f := c.footer()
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
