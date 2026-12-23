package webpanel

import (
	"regexp"
	"slices"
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

// An existing key identifies one instrument, even when it looks like an
// alias for another. Apply aliases only to new input in the selected market.
func (p *Panel) inputSymbol(value, market string) string {
	code := strings.Map(func(r rune) rune {
		r = narrowASCII(r)
		if unicode.IsSpace(r) {
			return -1
		}
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, value)
	if market == "binance" {
		if !strings.ContainsAny(code, "/_-") || slices.Contains(p.cfg.Markets.Binance.Symbols, code) {
			return code
		}
		return cryptoSeparators.Replace(code)
	}
	if p.cfg.EquitySource == "binance_stocks" {
		return strings.TrimSuffix(code, "/USDT")
	}
	if len(code) > len("USDT") && strings.HasSuffix(code, "USDT") && !slices.Contains(p.cfg.Markets.Alpaca.Symbols, code) {
		base := strings.TrimSuffix(code, "USDT")
		return strings.TrimSuffix(strings.TrimSuffix(base, "/"), "-")
	}
	return code
}

var cryptoSeparators = strings.NewReplacer("/", "", "_", "", "-", "")

func (p *Panel) inputSymbols(symbols []string, market string) []string {
	result := make([]string, 0, len(symbols))
	seen := make(map[string]bool, len(symbols))
	for _, symbol := range symbols {
		code := p.inputSymbol(symbol, market)
		if !seen[code] {
			seen[code] = true
			result = append(result, code)
		}
	}
	return result
}
