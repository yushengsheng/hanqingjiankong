package runtime

import (
	"marketwatch/internal/monitor"
	"time"
)

type loggedResult struct {
	status, detail, feed string
	at                   time.Time
}

func (g *generation) shouldLog(r monitor.Result, now time.Time) bool {
	if g.logged == nil {
		g.logged = map[string]loggedResult{}
	}
	key := r.Market + ":" + r.Symbol + ":" + r.RuleID
	prev, ok := g.logged[key]
	if ok && r.Status == prev.status && r.Detail == prev.detail && r.Feed == prev.feed && r.Status != "triggered" && now.Sub(prev.at) < 5*time.Minute {
		return false
	}
	g.logged[key] = loggedResult{r.Status, r.Detail, r.Feed, now}
	return true
}
