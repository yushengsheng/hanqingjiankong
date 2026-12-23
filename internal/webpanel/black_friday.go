package webpanel

import "marketwatch/internal/blackfriday"

// The offers cache has its own lifetime, independent of settings revisions.
func NewBlackFriday(statePath string) *blackfriday.Service {
	return blackfriday.New(statePath+".black-friday.json", atomicWrite)
}
