package webpanel

import (
	"regexp"
	"strings"
	"unicode"
)

// Match a whole maximal unit token, so milliseconds cannot be consumed as
// minutes + seconds and unknown words are preserved for strict rejection.
var durationUnitToken = regexp.MustCompile(`\p{L}+`)

var durationUnits = map[string]string{
	"纳秒": "ns", "ns": "ns", "nanosecond": "ns", "nanoseconds": "ns",
	"微秒": "us", "us": "us", "µs": "us", "μs": "us", "microsecond": "us", "microseconds": "us",
	"毫秒": "ms", "ms": "ms", "millisecond": "ms", "milliseconds": "ms",
	"秒": "s", "s": "s", "sec": "s", "secs": "s", "second": "s", "seconds": "s",
	"分钟": "m", "分": "m", "m": "m", "min": "m", "mins": "m", "minute": "m", "minutes": "m",
	"小时": "h", "时": "h", "h": "h", "hr": "h", "hrs": "h", "hour": "h", "hours": "h",
	"天": "d", "d": "d", "day": "d", "days": "d",
}

// normalizeSettingsInput is only for typed panel API input. The resulting YAML
// must still pass config.Parse; file import and persisted-state parsing stay strict.
func normalizeSettingsInput(d *Settings) {
	d.Markets.Binance.Symbols = normalizeSymbols(d.Markets.Binance.Symbols, true)
	d.Markets.Alpaca.Symbols = normalizeMarketSymbols(d.Markets.Alpaca.Symbols, "alpaca", d.EquitySource)
	d.PollInterval = normalizeDurationInput(d.PollInterval)
	for _, group := range []*MarketForm{&d.Markets.Binance, &d.Markets.Alpaca} {
		for i := range group.Strategies {
			s := &group.Strategies[i]
			s.Window = normalizeDurationInput(s.Window)
			s.Cooldown = normalizeDurationInput(s.Cooldown)
			s.AnchorTolerance = normalizeDurationInput(s.AnchorTolerance)
			s.MaxPriceAge = normalizeDurationInput(s.MaxPriceAge)
		}
	}
}

func normalizeDurationInput(value string) string {
	runes := make([]rune, 0, len(value))
	for _, r := range value {
		r = narrowASCII(r)
		if unicode.IsSpace(r) {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		runes = append(runes, r)
	}
	return durationUnitToken.ReplaceAllStringFunc(string(runes), func(unit string) string {
		if canonical, ok := durationUnits[unit]; ok {
			return canonical
		}
		return unit
	})
}

// narrowASCII intentionally does not apply general Unicode compatibility folding.
func narrowASCII(r rune) rune {
	if r >= '\uff01' && r <= '\uff5e' {
		return r - '\uff01' + '!'
	}
	if r == '\u3000' {
		return ' '
	}
	return r
}

// Only typed API inputs use these aliases; persisted YAML is never migrated.
func normalizeMarketSymbols(symbols []string, market, equitySource string) []string {
	canonical := normalizeSymbols(symbols, market == "binance")
	if market == "alpaca" && equitySource == "binance_stocks" {
		// Only the explicit slash form is an alias. A ticker ending in USDT
		// is not evidence that it is a contract code; persisted keys stay intact.
		for i, symbol := range canonical {
			if strings.HasSuffix(symbol, "/USDT") {
				canonical[i] = strings.TrimSuffix(symbol, "/USDT")
			}
		}
		return normalizeSymbols(canonical, false)
	}
	if market != "alpaca" || equitySource != "binance_futures" {
		return canonical
	}
	result := make([]string, 0, len(canonical))
	seen := map[string]bool{}
	for _, symbol := range canonical {
		if strings.HasSuffix(symbol, "USDT") && len(symbol) > len("USDT") {
			symbol = strings.TrimSuffix(symbol, "USDT")
			symbol = strings.TrimSuffix(strings.TrimSuffix(symbol, "/"), "-")
		}
		if !seen[symbol] {
			seen[symbol] = true
			result = append(result, symbol)
		}
	}
	return result
}

func normalizeSymbols(symbols []string, crypto bool) []string {
	result := make([]string, 0, len(symbols))
	seen := make(map[string]bool, len(symbols))
	for _, symbol := range symbols {
		runes := make([]rune, 0, len(symbol))
		for _, r := range symbol {
			r = narrowASCII(r)
			if unicode.IsSpace(r) || crypto && (r == '/' || r == '_' || r == '-') {
				continue
			}
			if r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			runes = append(runes, r)
		}
		canonical := string(runes)
		if !seen[canonical] {
			seen[canonical] = true
			result = append(result, canonical)
		}
	}
	return result
}
