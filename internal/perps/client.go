package perps

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	baseURL     = "https://api.perpetuals.polymarket.com/v1/info"
	Interval    = 4 * time.Hour
	intervalArg = "4h"
)

type Instrument struct {
	ID       int    `json:"instrument_id"`
	Symbol   string `json:"symbol"`
	Display  string `json:"display_symbol"`
	Category string `json:"category"`
	Base     string `json:"base_asset"`
	Close    bool   `json:"close_only"`
	Leverage int    `json:"max_leverage"`
}

func (i Instrument) Name() string {
	s := i.Display
	if s == "" {
		s = i.Symbol
	}
	return strings.TrimSuffix(s, "-USD")
}

type Ticker struct {
	ID           int    `json:"instrument_id"`
	MarkPrice    string `json:"mark_price"`
	LastPrice    string `json:"last_price"`
	IndexPrice   string `json:"index_price"`
	FundingRate  string `json:"funding_rate"`
	OpenInterest string `json:"open_interest"`
	LongCount    int    `json:"long_count"`
	ShortCount   int    `json:"short_count"`
}

type FundingRate struct {
	Time time.Time
	Rate float64
}

type Candle struct {
	Time   time.Time
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

type Client struct {
	HTTP *http.Client
	Base string
}

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second}, Base: baseURL}
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	u := c.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d: %.200s", path, resp.StatusCode, body)
	}
	return json.Unmarshal(body, out)
}

func (c *Client) Instruments(ctx context.Context) ([]Instrument, error) {
	var out []Instrument
	err := c.get(ctx, "/instruments", nil, &out)
	return out, err
}

func (c *Client) Tickers(ctx context.Context) (map[int]Ticker, error) {
	var list []Ticker
	if err := c.get(ctx, "/tickers", nil, &list); err != nil {
		return nil, err
	}
	out := make(map[int]Ticker, len(list))
	for _, t := range list {
		out[t.ID] = t
	}
	return out, nil
}

const maxCandlePages = 50

func (c *Client) FundingBefore(ctx context.Context, id int, end time.Time) ([]FundingRate, bool, error) {
	q := url.Values{
		"instrument_id":   {strconv.Itoa(id)},
		"start_timestamp": {"0"},
		"end_timestamp":   {strconv.FormatInt(end.UnixMilli(), 10)},
	}
	var resp struct {
		Data []struct {
			Rate string `json:"funding_rate"`
			Time int64  `json:"timestamp"`
		} `json:"data"`
		More bool `json:"more"`
	}
	if err := c.get(ctx, "/funding", q, &resp); err != nil {
		return nil, false, err
	}
	out := make([]FundingRate, 0, len(resp.Data))
	for _, d := range resp.Data {
		v, err := strconv.ParseFloat(d.Rate, 64)
		if err != nil {
			return nil, false, fmt.Errorf("funding rate: %w", err)
		}
		out = append(out, FundingRate{Time: time.UnixMilli(d.Time).UTC(), Rate: v})
	}
	return out, resp.More, nil
}

func (c *Client) Candles(ctx context.Context, id int, since time.Time) ([]Candle, error) {
	return c.CandlesBetween(ctx, id, since, time.Time{})
}

func (c *Client) CandlesBetween(ctx context.Context, id int, since, until time.Time) ([]Candle, error) {
	var out []Candle
	for range maxCandlePages {
		page, more, err := c.candlePage(ctx, id, since)
		if err != nil {
			return out, err
		}
		out = append(out, page...)
		if !more || len(page) == 0 {
			break
		}
		last := page[len(page)-1].Time
		if !until.IsZero() && !last.Before(until) {
			break
		}
		since = last.Add(time.Millisecond)
	}
	return out, nil
}

func (c *Client) candlePage(ctx context.Context, id int, since time.Time) ([]Candle, bool, error) {
	q := url.Values{
		"instrument_id":   {strconv.Itoa(id)},
		"interval":        {intervalArg},
		"start_timestamp": {strconv.FormatInt(since.UnixMilli(), 10)},
	}
	var resp struct {
		Data [][]json.RawMessage `json:"data"`
		More bool                `json:"more"`
	}
	if err := c.get(ctx, "/klines", q, &resp); err != nil {
		return nil, false, err
	}
	out := make([]Candle, 0, len(resp.Data))
	for _, row := range resp.Data {
		if len(row) < 6 {
			continue
		}
		var ts int64
		if err := json.Unmarshal(row[0], &ts); err != nil {
			return nil, false, fmt.Errorf("candle time: %w", err)
		}
		var vals [5]float64
		for i := range vals {
			v, err := number(row[i+1])
			if err != nil {
				return nil, false, fmt.Errorf("candle field %d: %w", i+1, err)
			}
			vals[i] = v
		}
		out = append(out, Candle{
			Time:   time.UnixMilli(ts).UTC(),
			Open:   vals[0],
			High:   vals[1],
			Low:    vals[2],
			Close:  vals[3],
			Volume: vals[4],
		})
	}
	return out, resp.More, nil
}

func number(raw json.RawMessage) (float64, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strconv.ParseFloat(s, 64)
	}
	var f float64
	err := json.Unmarshal(raw, &f)
	return f, err
}

func parse(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
