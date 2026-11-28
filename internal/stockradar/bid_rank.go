package stockradar

import (
	"math"
	"sort"
	"time"
)

// BidRankView is a display-only ranking. Its history is bounded and local to
// this process; neither a REST snapshot nor an original price can seed it.
type BidRankView struct {
	Gainers map[string][]BidRankItem `json:"gainers"`
	Losers  map[string][]BidRankItem `json:"losers"`
}

type BidRankItem struct {
	Symbol      string  `json:"symbol"`
	Market      string  `json:"market"`
	Price       float64 `json:"price"`
	QuoteTime   string  `json:"quote_time"`
	AnchorPrice float64 `json:"anchor_price"`
	AnchorTime  string  `json:"anchor_time"`
	Change      float64 `json:"change"`
}

func newBidRankView() BidRankView {
	v := BidRankView{make(map[string][]BidRankItem, len(windows)), make(map[string][]BidRankItem, len(windows))}
	for _, w := range windows {
		v.Gainers[w.name], v.Losers[w.name] = []BidRankItem{}, []BidRankItem{}
	}
	return v
}

// The caller holds the scanner read lock and has checked liveBid. Compare only
// against real, on-time WS buy-one samples no later than the target time.
func (v BidRankView) add(e *entry) {
	var quoteTime string
	for i, w := range windows {
		history, tolerance := &e.bidLong, longTolerance
		if i == 0 {
			history, tolerance = &e.bidShort, shortTolerance
		}
		anchor, ok := history.anchor(e.bid.At-w.duration.Milliseconds(), tolerance)
		if !ok {
			continue
		}
		change := (e.bid.Price - anchor.price) / anchor.price * 100
		if change == 0 || math.IsNaN(change) || math.IsInf(change, 0) {
			continue
		}
		if quoteTime == "" {
			quoteTime = formatTime(time.UnixMilli(e.bid.At))
		}
		rows := v.Losers
		if change > 0 {
			rows = v.Gainers
		}
		items := rows[w.name]
		index := sort.Search(len(items), func(i int) bool {
			if items[i].Change == change {
				return e.Symbol < items[i].Symbol
			}
			return math.Abs(change) > math.Abs(items[i].Change)
		})
		if index >= 10 {
			continue
		}
		if len(items) < 10 {
			items = append(items, BidRankItem{})
		}
		copy(items[index+1:], items[index:])
		items[index] = BidRankItem{Symbol: e.Symbol, Market: Market, Price: e.bid.Price, QuoteTime: quoteTime,
			AnchorPrice: anchor.price, AnchorTime: formatTime(time.UnixMilli(anchor.millis())), Change: change}
		rows[w.name] = items
	}
}
