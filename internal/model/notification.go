package model

import "time"

type TelegramResult struct {
	Status     string
	RetryAfter time.Duration
}

// TelegramDeadline caps delivery at 15 minutes, or the alert deadline if earlier.
func (e Event) TelegramDeadline() time.Time {
	if limit := e.CreatedAt.Add(15 * time.Minute); limit.Before(e.ExpiresAt) {
		return limit
	}
	return e.ExpiresAt
}
