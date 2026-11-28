package stockradar

import (
	"math"
	"sort"
	"time"

	"marketwatch/internal/extreme"
)

const (
	shortStep      = 30 * time.Second
	longStep       = 5 * time.Minute
	shortTolerance = time.Minute
	longTolerance  = 7 * time.Minute
)

type window struct {
	name     string
	duration time.Duration
}

var windows = [...]window{{"5m", 5 * time.Minute}, {"1h", time.Hour}, {"4h", 4 * time.Hour}, {"24h", 24 * time.Hour}}

// sample packs the normalized active phase into the low bits of epoch ms.
// Each ring retains only the first genuine source sample of each time bucket.
// It never substitutes the bucket's time for the actual provider time.
type sample struct {
	stamp int64
	price float64
}

func (p sample) millis() int64 { return p.stamp >> 3 }

func phaseCode(phase string) int64 {
	switch phase {
	case "ON":
		return 1
	case "PRE":
		return 2
	case "O":
		return 3
	case "POST":
		return 4
	}
	return 0
}

type ring struct {
	data []sample
	head int
}

func (r *ring) at(i int) sample { return r.data[(r.head+i)%len(r.data)] }

func (r *ring) add(p sample, step time.Duration, capacity int) {
	n := len(r.data)
	if n > 0 && r.at(n-1).millis()/step.Milliseconds() == p.millis()/step.Milliseconds() {
		return
	}
	if n < capacity {
		if n == cap(r.data) {
			d := make([]sample, n, min(max(4, n*2), capacity))
			copy(d, r.data)
			r.data = d
		}
		r.data = append(r.data, p)
	} else {
		r.data[r.head] = p
		r.head = (r.head + 1) % capacity
	}
}

func (r *ring) anchor(target int64, tolerance time.Duration) (sample, bool) {
	i := sort.Search(len(r.data), func(i int) bool { return r.at(i).millis() > target }) - 1
	if i < 0 {
		return sample{}, false
	}
	p := r.at(i)
	return p, target-p.millis() <= tolerance.Milliseconds()
}

func (e *entry) sampleQuote() {
	p := sample{e.quote.Time<<3 | phaseCode(e.quote.Phase), e.quote.Price}
	e.short.add(p, shortStep, 13)
	e.long.add(p, longStep, 291)
}

type move struct {
	anchor sample
	change float64
	ok     bool
}

func (s *Scanner) moves(e *entry) (m [len(windows)]move) {
	// Compare two actual price endpoints. Neither the snapshot phase nor
	// the space between samples is used to infer a trading status or price.
	for i, w := range windows {
		target := e.quote.Time - w.duration.Milliseconds()
		history, tolerance := &e.long, longTolerance
		if i == 0 {
			history, tolerance = &e.short, shortTolerance
		}
		p, ok := history.anchor(target, tolerance)
		if !ok {
			continue
		}
		change := (e.quote.Price - p.price) / p.price * 100
		if math.IsInf(change, 0) || math.IsNaN(change) {
			continue
		}
		m[i] = move{p, change, true}
	}
	return m
}

func rank(e *entry, m [len(windows)]move) extreme.RankItem {
	return extreme.RankItem{Symbol: e.Symbol, Market: Market, Price: e.quote.Price, QuoteTime: formatTime(time.UnixMilli(e.quote.Time)),
		Change5m: m[0].change, Has5m: m[0].ok, Change1h: m[1].change, Has1h: m[1].ok, Change4h: m[2].change, Has4h: m[2].ok, Change24h: m[3].change, Has24h: m[3].ok}
}

func insertRank(items []extreme.RankItem, r extreme.RankItem, up bool) []extreme.RankItem {
	index := sort.Search(len(items), func(i int) bool {
		if r.Change == items[i].Change {
			return r.Symbol < items[i].Symbol
		}
		if up {
			return r.Change > items[i].Change
		}
		return r.Change < items[i].Change
	})
	if index >= 10 {
		return items
	}
	if len(items) < 10 {
		items = append(items, extreme.RankItem{})
	}
	copy(items[index+1:], items[index:])
	items[index] = r
	return items
}
