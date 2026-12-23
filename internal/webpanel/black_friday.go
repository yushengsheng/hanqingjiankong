package webpanel

import (
	"sync"

	"marketwatch/internal/blackfriday"
)

// The offers cache has its own lifetime, independent of settings revisions.
func NewBlackFriday(statePath string) *blackfriday.Service {
	return blackfriday.New(statePath+".black-friday.json", atomicWrite)
}

// Keep one publication per panel. Expiry and refresh decisions belong to the
// collector, including updates with the same Checked timestamp.
type offerResponses struct {
	mu    sync.Mutex
	view  *blackfriday.Snapshot
	reply snapshotResponse
}

func (c *offerResponses) response(view *blackfriday.Snapshot) snapshotResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.view != view || c.reply == nil {
		c.view, c.reply = view, cachedJSON(view)
	}
	return c.reply
}
