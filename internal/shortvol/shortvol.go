package shortvol

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	baseURL   = "https://cdn.finra.org/equity/regsho/daily/CNMSshvol"
	userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

	Baseline = 20
)

type Day struct {
	Date   string  `json:"date"`
	Short  float64 `json:"short"`
	Exempt float64 `json:"exempt"`
	Total  float64 `json:"total"`
}

func (d Day) Pct() float64 {
	if d.Total <= 0 {
		return 0
	}
	return d.Short / d.Total * 100
}

func FinraSymbol(symbol string) string {
	return strings.ReplaceAll(strings.ToUpper(symbol), "-", "/")
}

var client = &http.Client{Timeout: 60 * time.Second}

func Fetch(date time.Time, symbols []string) (map[string]Day, bool, error) {
	req, err := http.NewRequest(http.MethodGet, baseURL+date.Format("20060102")+".txt", nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("fetching finra short volume for %s: %w", date.Format(time.DateOnly), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("finra short volume for %s returned status %d", date.Format(time.DateOnly), resp.StatusCode)
	}
	rows, err := Parse(resp.Body, symbols)
	if err != nil {
		return nil, false, fmt.Errorf("parsing finra short volume for %s: %w", date.Format(time.DateOnly), err)
	}
	return rows, true, nil
}

func Parse(r io.Reader, symbols []string) (map[string]Day, error) {
	want := make(map[string]string, len(symbols))
	for _, s := range symbols {
		want[FinraSymbol(s)] = s
	}
	out := map[string]Day{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	header := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if header {
			header = false
			if !strings.HasPrefix(line, "Date|Symbol|ShortVolume") {
				return nil, fmt.Errorf("unexpected header %q", line)
			}
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 5 {
			continue
		}
		symbol, ok := want[parts[1]]
		if !ok {
			continue
		}
		date, err := time.Parse("20060102", parts[0])
		if err != nil {
			continue
		}
		short, err1 := strconv.ParseFloat(parts[2], 64)
		exempt, err2 := strconv.ParseFloat(parts[3], 64)
		total, err3 := strconv.ParseFloat(parts[4], 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		out[symbol] = Day{Date: date.Format(time.DateOnly), Short: short, Exempt: exempt, Total: total}
	}
	if header {
		return nil, fmt.Errorf("empty file")
	}
	return out, sc.Err()
}

type Summary struct {
	Date        string   `json:"date"`
	ShortPct    float64  `json:"shortPct"`
	BaselinePct *float64 `json:"baselinePct"`
	SpikePts    *float64 `json:"spikePts"`
}

func Summarize(days []Day) (Summary, bool) {
	if len(days) == 0 {
		return Summary{}, false
	}
	last := days[len(days)-1]
	s := Summary{Date: last.Date, ShortPct: last.Pct()}
	if base, ok := BaselineAt(days, len(days)-1); ok {
		spike := s.ShortPct - base
		s.BaselinePct, s.SpikePts = &base, &spike
	}
	return s, true
}

func BaselineAt(days []Day, i int) (float64, bool) {
	if i < Baseline {
		return 0, false
	}
	sum := 0.0
	for _, d := range days[i-Baseline : i] {
		sum += d.Pct()
	}
	return sum / Baseline, true
}

func WeekdaysBack(today time.Time, n int) []time.Time {
	d := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	var out []time.Time
	for i := 0; i <= n; i++ {
		day := d.AddDate(0, 0, -i)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		out = append(out, day)
	}
	return out
}
