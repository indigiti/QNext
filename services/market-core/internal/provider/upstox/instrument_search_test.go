package upstox

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type instrumentSearchFixture struct {
	t     *testing.T
	calls int
	body  string
}

func (f *instrumentSearchFixture) Do(req *http.Request) (*http.Response, error) {
	f.calls++
	if req.URL.Host != "api.upstox.com" || req.URL.Query().Get("exchanges") != "NSE" ||
		req.URL.Query().Get("records") != "20" || req.Header.Get("Authorization") != "Bearer fixture" {
		f.t.Fatal("unexpected provider request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestInstrumentSearchBoundedAndReadOnly(t *testing.T) {
	fixture := &instrumentSearchFixture{t: t, body: `{"status":"success","data":[{"name":"Reliance","exchange":"NSE","segment":"NSE_EQ","trading_symbol":"RELIANCE","instrument_key":"NSE_EQ|INE002A01018","instrument_type":"EQ"}],"meta_data":{"page":{"page_number":1,"total_pages":2,"total_records":21}}}`}
	s := NewInstrumentSearch("fixture", fixture)
	for i := 0; i < 2; i++ {
		got, err := s.Search(context.Background(), "NSE", "Reliance", 1)
		if err != nil {
			t.Fatal(err)
		}
		result := got.(InstrumentSearchResult)
		if len(result.Instruments) != 1 || result.Page.TotalRecords != 21 {
			t.Fatalf("unexpected discovery: %+v", result)
		}
	}
	if fixture.calls != 1 {
		t.Fatal("cache missed")
	}
	if _, err := s.Search(context.Background(), "NSE", "Nifty", 1); err == nil {
		t.Fatal("rate limit ignored")
	}
	if _, err := s.Search(context.Background(), "MCX", "Gold", 1); err == nil {
		t.Fatal("unsupported exchange accepted")
	}
	fixture.body = strings.ReplaceAll(fixture.body, "NSE_EQ|", "BSE_EQ|")
	invalid := NewInstrumentSearch("fixture", fixture)
	if _, err := invalid.Search(context.Background(), "NSE", "Reliance", 1); err == nil {
		t.Fatal("cross-exchange key accepted")
	}
}
