// Package provider supplies bounded, read-only market-data adapters.
package provider

import (
	"context"
	"errors"
	"time"

	"marketwatch/internal/model"
)

var ErrMarketClosed = errors.New("market regular session is closed")
var ErrNoHistory = errors.New("no closed historical bar within tolerance")
var ErrMarketHalted = errors.New("stock trading is halted or unavailable")
var ErrStreamDisconnected = errors.New("stock quote stream is disconnected")
var ErrStockWarmingUp = errors.New("waiting for an initial stock quote")

func validSymbol(symbol string) bool {
	if len(symbol) == 0 || len(symbol) > 32 {
		return false
	}
	for _, c := range symbol {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return symbol[0] != '.' && symbol[0] != '-' && symbol[0] != '_'
}

func validRange(target time.Time, tolerance time.Duration) bool {
	return validTime(target) && tolerance >= 0 && validTime(target.Add(-tolerance).Add(-time.Minute))
}

// Feed uses actual trade timestamps and fully closed historical bar timestamps.
type Feed interface {
	Latest(context.Context, string) (model.Quote, error)
	Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error)
}
