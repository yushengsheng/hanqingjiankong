package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"marketwatch/internal/model"
)

// ErrCredentialsMissing identifies a private alert feed without configured credentials.
var ErrCredentialsMissing = errors.New("market provider credentials are required")

// YahooObservation supplies USD public stock reference prices for Observe only.
// Yahoo may return delayed or closed-session values; this is neither an entitled
// real-time feed nor suitable for alert evaluation. Only actual metadata trade
// prices/timestamps are used; chart bars never synthesize a latest quote.
type YahooObservation struct{ client *http.Client }

var _ Feed = (*YahooObservation)(nil)

// NewYahooObservation creates a bounded, credential-free, nonredirecting client.
func NewYahooObservation(client *http.Client) *YahooObservation {
	publicClient := noRedirectClient(client)
	// Never reuse a caller's authenticated cookie jar for this public feed.
	publicClient.Jar = nil
	return &YahooObservation{client: publicClient}
}

// Latest preserves symbol exactly and returns the actual regular-market trade time.
func (y *YahooObservation) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	if !validSymbol(symbol) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	var response struct {
		Chart struct {
			Result []struct {
				Meta struct {
					Symbol    string  `json:"symbol"`
					Currency  string  `json:"currency"`
					Price     float64 `json:"regularMarketPrice"`
					Timestamp int64   `json:"regularMarketTime"`
				} `json:"meta"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		} `json:"chart"`
	}
	err := getJSON(ctx, y.client, "https://query1.finance.yahoo.com", "/v8/finance/chart/"+url.PathEscape(symbol), url.Values{"range": {"1d"}, "interval": {"1m"}}, http.Header{"User-Agent": {"Mozilla/5.0"}}, &response)
	if err != nil {
		return model.Quote{}, err
	}
	if len(response.Chart.Result) != 1 || (len(response.Chart.Error) != 0 && string(response.Chart.Error) != "null") {
		return model.Quote{}, errResponse
	}
	meta := response.Chart.Result[0].Meta
	timestamp := time.Unix(meta.Timestamp, 0).UTC()
	if !strings.EqualFold(meta.Symbol, symbol) || meta.Currency != "USD" || !validPrice(meta.Price) || !validTime(timestamp) || timestamp.After(time.Now()) {
		return model.Quote{}, errResponse
	}
	return model.Quote{Market: "alpaca", Symbol: symbol, Feed: "yahoo-public", Price: meta.Price, Time: timestamp}, nil
}

// Anchor always refuses, without HTTP, so this observation adapter cannot supply alerts.
func (y *YahooObservation) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	return model.Quote{}, ErrNoHistory
}
