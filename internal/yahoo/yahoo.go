// Package yahoo fetches daily OHLCV bars and fundamentals from Yahoo
// Finance's public (unofficial) APIs.
package yahoo

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

var chartClient = &http.Client{Timeout: 20 * time.Second}

type Bar struct {
	Time   time.Time
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

type Split struct {
	Time  time.Time
	Ratio float64
}

type History struct {
	Bars   []Bar
	Splits []Split
}

type chartResponse struct {
	Chart struct {
		Result []struct {
			Timestamp []int64 `json:"timestamp"`
			Events    struct {
				Splits map[string]struct {
					Date        int64   `json:"date"`
					Numerator   float64 `json:"numerator"`
					Denominator float64 `json:"denominator"`
				} `json:"splits"`
			} `json:"events"`
			Indicators struct {
				Quote []struct {
					Open   []*float64 `json:"open"`
					High   []*float64 `json:"high"`
					Low    []*float64 `json:"low"`
					Close  []*float64 `json:"close"`
					Volume []*float64 `json:"volume"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

func FetchDaily(symbol, rangeStr string) ([]Bar, error) {
	history, err := FetchHistory(symbol, rangeStr)
	return history.Bars, err
}

func FetchHistory(symbol, rangeStr string) (History, error) {
	url := fmt.Sprintf(
		"https://query1.finance.yahoo.com/v8/finance/chart/%s?range=%s&interval=1d&events=split",
		symbol, rangeStr,
	)

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return History{}, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := chartClient.Do(req)
	if err != nil {
		return History{}, fmt.Errorf("fetching yahoo chart data: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return History{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return History{}, fmt.Errorf("yahoo chart api returned status %d: %s", resp.StatusCode, string(body))
	}

	return parseHistory(symbol, body)
}

func parseHistory(symbol string, body []byte) (History, error) {
	var parsed chartResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return History{}, fmt.Errorf("decoding yahoo chart response: %w", err)
	}
	if parsed.Chart.Error != nil {
		return History{}, fmt.Errorf("yahoo chart api error: %s", parsed.Chart.Error.Description)
	}
	if len(parsed.Chart.Result) == 0 || len(parsed.Chart.Result[0].Indicators.Quote) == 0 {
		return History{}, fmt.Errorf("yahoo chart api returned no data for %s", symbol)
	}

	result := parsed.Chart.Result[0]
	quote := result.Indicators.Quote[0]

	bars := make([]Bar, 0, len(result.Timestamp))
	for i, ts := range result.Timestamp {
		if i >= len(quote.Open) || i >= len(quote.High) || i >= len(quote.Low) ||
			i >= len(quote.Close) || i >= len(quote.Volume) {
			continue
		}
		if quote.Open[i] == nil || quote.High[i] == nil || quote.Low[i] == nil ||
			quote.Close[i] == nil || quote.Volume[i] == nil {
			continue
		}
		bars = append(bars, Bar{
			Time:   time.Unix(ts, 0).UTC(),
			Open:   *quote.Open[i],
			High:   *quote.High[i],
			Low:    *quote.Low[i],
			Close:  *quote.Close[i],
			Volume: *quote.Volume[i],
		})
	}

	var splits []Split
	for _, s := range result.Events.Splits {
		if s.Numerator > 0 && s.Denominator > 0 {
			splits = append(splits, Split{Time: time.Unix(s.Date, 0).UTC(), Ratio: s.Numerator / s.Denominator})
		}
	}

	return History{Bars: bars, Splits: splits}, nil
}
