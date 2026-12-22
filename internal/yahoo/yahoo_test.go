package yahoo

import "testing"

func TestParseHistory(t *testing.T) {
	body := `{"chart":{"result":[{"timestamp":[1795012200,1795098600,1795185000],
		"events":{"splits":{"1795185000":{"date":1795185000,"numerator":8,"denominator":1,"splitRatio":"8:1"}}},
		"indicators":{"quote":[{"open":[1,null,3],"high":[1,2,3],"low":[1,2,3],"close":[1,2,3],"volume":[1,2,3]}]}}],"error":null}}`
	h, err := parseHistory("SNDK", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Bars) != 2 || h.Bars[1].Close != 3 {
		t.Fatalf("bars %+v", h.Bars)
	}
	if len(h.Splits) != 1 || h.Splits[0].Ratio != 8 || h.Splits[0].Time.Unix() != 1795185000 {
		t.Fatalf("splits %+v", h.Splits)
	}
}
