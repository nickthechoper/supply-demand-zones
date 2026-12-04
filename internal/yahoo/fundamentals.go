package yahoo

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"time"
)

type Fundamentals struct {
	PERatio            *float64
	ForwardPERatio     *float64
	PEGRatio           *float64
	PSRatio            *float64
	RevenueGrowthPct   *float64
	NetMarginPct       *float64
	OperatingMarginPct *float64
	ROICPct            *float64
	SharesShort        *float64
	SharesShortPrior   *float64
	ShortPctFloat      *float64
	ShortRatio         *float64
	ShortDate          string
}

type ttmRevenueTimeseriesResponse struct {
	Timeseries struct {
		Result []struct {
			TrailingTotalRevenue []struct {
				ReportedValue quoteSummaryFloat `json:"reportedValue"`
			} `json:"trailingTotalRevenue"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"timeseries"`
}

type fundamentalsResponse struct {
	QuoteSummary struct {
		Result []struct {
			SummaryDetail struct {
				TrailingPE                   quoteSummaryFloat `json:"trailingPE"`
				PriceToSalesTrailing12Months quoteSummaryFloat `json:"priceToSalesTrailing12Months"`
			} `json:"summaryDetail"`
			DefaultKeyStatistics struct {
				PegRatio              quoteSummaryFloat `json:"pegRatio"`
				ForwardPE             quoteSummaryFloat `json:"forwardPE"`
				BookValue             quoteSummaryFloat `json:"bookValue"`
				SharesOutstanding     quoteSummaryFloat `json:"sharesOutstanding"`
				SharesShort           quoteSummaryFloat `json:"sharesShort"`
				SharesShortPriorMonth quoteSummaryFloat `json:"sharesShortPriorMonth"`
				ShortPercentOfFloat   quoteSummaryFloat `json:"shortPercentOfFloat"`
				ShortRatio            quoteSummaryFloat `json:"shortRatio"`
				DateShortInterest     quoteSummaryDate  `json:"dateShortInterest"`
			} `json:"defaultKeyStatistics"`
			FinancialData struct {
				RevenueGrowth    quoteSummaryFloat `json:"revenueGrowth"`
				ProfitMargins    quoteSummaryFloat `json:"profitMargins"`
				OperatingMargins quoteSummaryFloat `json:"operatingMargins"`
				TotalCash        quoteSummaryFloat `json:"totalCash"`
				TotalDebt        quoteSummaryFloat `json:"totalDebt"`
			} `json:"financialData"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"quoteSummary"`
}

const assumedTaxRate = 0.21

func FetchFundamentals(symbol string) (Fundamentals, error) {
	client, crumb, err := NewAuthedClient()
	if err != nil {
		return Fundamentals{}, err
	}
	return FetchFundamentalsWithClient(client, crumb, symbol)
}

func FetchFundamentalsWithClient(client *http.Client, crumb string, symbol string) (Fundamentals, error) {
	dataURL := fmt.Sprintf(
		"https://query1.finance.yahoo.com/v10/finance/quoteSummary/%s?modules=defaultKeyStatistics,financialData,summaryDetail&crumb=%s",
		symbol, url.QueryEscape(crumb),
	)
	body, err := get(client, dataURL)
	if err != nil {
		return Fundamentals{}, fmt.Errorf("fetching yahoo fundamentals: %w", err)
	}

	var parsed fundamentalsResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Fundamentals{}, fmt.Errorf("decoding yahoo quoteSummary response: %w", err)
	}
	if parsed.QuoteSummary.Error != nil {
		return Fundamentals{}, fmt.Errorf("yahoo quoteSummary api error: %s", parsed.QuoteSummary.Error.Description)
	}
	if len(parsed.QuoteSummary.Result) == 0 {
		return Fundamentals{}, fmt.Errorf("yahoo quoteSummary api returned no data for %s", symbol)
	}

	result := parsed.QuoteSummary.Result[0]
	f := Fundamentals{
		PERatio:        result.SummaryDetail.TrailingPE.Raw,
		ForwardPERatio: result.DefaultKeyStatistics.ForwardPE.Raw,
		PEGRatio:       result.DefaultKeyStatistics.PegRatio.Raw,
		PSRatio:        result.SummaryDetail.PriceToSalesTrailing12Months.Raw,
	}
	ks := result.DefaultKeyStatistics
	f.SharesShort, f.SharesShortPrior, f.ShortRatio, f.ShortDate = ks.SharesShort.Raw, ks.SharesShortPriorMonth.Raw, ks.ShortRatio.Raw, ks.DateShortInterest.Fmt
	if v := ks.ShortPercentOfFloat.Raw; v != nil {
		pct := *v * 100
		f.ShortPctFloat = &pct
	}
	if v := result.FinancialData.ProfitMargins.Raw; v != nil {
		pct := *v * 100
		f.NetMarginPct = &pct
	}
	if v := result.FinancialData.OperatingMargins.Raw; v != nil {
		pct := *v * 100
		f.OperatingMarginPct = &pct
	}

	oldestRevenue, latestRevenue, err := fetchTTMRevenueSeries(client, crumb, symbol)
	if err == nil && oldestRevenue != nil && latestRevenue != nil && *oldestRevenue != 0 {
		pct := (*latestRevenue - *oldestRevenue) / math.Abs(*oldestRevenue) * 100
		f.RevenueGrowthPct = &pct
	} else if v := result.FinancialData.RevenueGrowth.Raw; v != nil {
		pct := *v * 100
		f.RevenueGrowthPct = &pct
	}

	f.ROICPct = computeROIC(
		f.OperatingMarginPct,
		latestRevenue,
		result.FinancialData.TotalDebt.Raw,
		result.FinancialData.TotalCash.Raw,
		result.DefaultKeyStatistics.BookValue.Raw,
		result.DefaultKeyStatistics.SharesOutstanding.Raw,
	)

	return f, nil
}

func fetchTTMRevenueSeries(client *http.Client, crumb string, symbol string) (oldest, latest *float64, err error) {
	period2 := time.Now().Unix()
	period1 := time.Now().AddDate(-2, 0, 0).Unix()
	dataURL := fmt.Sprintf(
		"https://query2.finance.yahoo.com/ws/fundamentals-timeseries/v1/finance/timeseries/%s?type=trailingTotalRevenue&period1=%d&period2=%d&crumb=%s",
		symbol, period1, period2, url.QueryEscape(crumb),
	)
	body, err := get(client, dataURL)
	if err != nil {
		return nil, nil, fmt.Errorf("fetching yahoo TTM revenue timeseries: %w", err)
	}

	var parsed ttmRevenueTimeseriesResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, nil, fmt.Errorf("decoding yahoo TTM revenue timeseries response: %w", err)
	}
	if parsed.Timeseries.Error != nil {
		return nil, nil, fmt.Errorf("yahoo timeseries api error: %s", parsed.Timeseries.Error.Description)
	}
	if len(parsed.Timeseries.Result) == 0 {
		return nil, nil, nil
	}

	for _, point := range parsed.Timeseries.Result[0].TrailingTotalRevenue {
		if point.ReportedValue.Raw == nil {
			continue
		}
		if oldest == nil {
			oldest = point.ReportedValue.Raw
		}
		latest = point.ReportedValue.Raw
	}
	if oldest == latest {
		return nil, nil, nil
	}

	return oldest, latest, nil
}

func computeROIC(operatingMarginPct, revenue, totalDebt, totalCash, bookValue, sharesOutstanding *float64) *float64 {
	if operatingMarginPct == nil || revenue == nil || totalDebt == nil || totalCash == nil || bookValue == nil || sharesOutstanding == nil {
		return nil
	}

	ebit := *operatingMarginPct / 100 * *revenue
	nopat := ebit * (1 - assumedTaxRate)
	totalEquity := *bookValue * *sharesOutstanding
	investedCapital := *totalDebt + totalEquity - *totalCash
	if investedCapital <= 0 {
		return nil
	}

	roic := nopat / investedCapital * 100
	return &roic
}
