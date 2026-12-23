package telegram

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"marketwatch/internal/model"
)

var (
	beijing       = time.FixedZone("UTC+8", 8*60*60)
	symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,31}$`)
)

func windowLabel(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%d 小时", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%d 分钟", d/time.Minute)
	default:
		return d.String()
	}
}

func currency(symbol string) string {
	for _, quote := range []string{"FDUSD", "USDT", "USDC", "TUSD", "BUSD", "BTC", "ETH", "BNB", "EUR", "USD", "TRY", "BRL", "AUD", "GBP", "JPY", "DAI"} {
		if len(symbol) > len(quote) && strings.HasSuffix(symbol, quote) {
			return " " + quote
		}
	}
	return ""
}

// Render only validated market facts. Never include custom messages, routing
// identifiers or credential data from the Webhook payload.
func formatAlert(e model.Event) string {
	window, err := time.ParseDuration(e.Window)
	if err != nil || window <= 0 || e.ID == "" || e.CreatedAt.IsZero() || !symbolPattern.MatchString(e.Symbol) {
		return ""
	}
	for _, value := range []float64{e.Price, e.AnchorPrice, e.Threshold, math.Abs(e.Change)} {
		if !(value > 0) || math.IsInf(value, 0) {
			return ""
		}
	}
	if !model.ReachesThreshold(math.Abs(e.Change), e.Threshold) ||
		e.Change > 0 && e.Direction != "up" || e.Change < 0 && e.Direction != "down" {
		return ""
	}
	market, unit, kind := "币安现货", currency(e.Symbol), "现价"
	switch e.Market {
	case "binance":
	case "alpaca":
		market, unit = "美股", " USD"
		if e.Feed == model.BinanceStockMidpointFeed {
			kind = "买卖中间价"
		} else if e.Feed == model.BinanceEquityPerpFeed {
			market, unit, kind = "美股永续合约", " USDT", "最新成交价"
		}
	default:
		return ""
	}
	direction := "上涨"
	if e.Change < 0 {
		direction = "下跌"
	}
	number := func(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }
	return fmt.Sprintf("【行情警报】%s %s\n%s内%s %.6g%% · 阈值 %s%%\n%s %s%s · 参考价 %s%s\n北京时间 %s",
		market, e.Symbol, windowLabel(window), direction, math.Abs(e.Change), number(e.Threshold),
		kind, number(e.Price), unit, number(e.AnchorPrice), unit, e.CreatedAt.In(beijing).Format(time.DateTime))
}
