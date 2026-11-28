package equation

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Run owns all network operations. Latest pages have priority, and the two spare
// slots in a normal five-second cycle alternate repair/detail work.
func (s *Service) Run(parent context.Context) error {
	s.mu.Lock()
	if s.closed || s.done != nil {
		s.mu.Unlock()
		return errors.New("采集器已启动或关闭")
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.workerStopped = true
		s.mu.Unlock()
		close(done)
	}()
	defer cancel()
	latestDue := make([]time.Time, len(channels))
	rotation := 0
	repairRotation := 0
	detailRotation := 0
	preferRepair := true
	for ctx.Err() == nil {
		now := s.now()
		selected := -1
		for n := 0; n < len(channels); n++ {
			i := (rotation + n) % len(channels)
			if !latestDue[i].After(now) {
				selected = i
				break
			}
		}
		if selected >= 0 {
			_ = s.fetchPage(ctx, channels[selected].key, false)
			latestDue[selected] = s.now().Add(5 * time.Second)
			rotation = (selected + 1) % len(channels)
			continue
		}
		worked := false
		for n := 0; n < 2 && !worked; n++ {
			if preferRepair {
				for j := 0; j < len(channels); j++ {
					i := (repairRotation + j) % len(channels)
					var cursor string
					if err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN r.error='' THEN c.cursor ELSE '' END FROM channels c JOIN repair_state r ON r.channel=c.key WHERE c.key=?`, channels[i].key).Scan(&cursor); err != nil {
						return err
					}
					if cursor != "" {
						_ = s.fetchPage(ctx, channels[i].key, true)
						repairRotation = (i + 1) % len(channels)
						worked = true
						break
					}
				}
			} else {
				for j := 0; j < len(channels); j++ {
					i := (detailRotation + j) % len(channels)
					var no int64
					err := s.db.QueryRowContext(ctx, `SELECT e.no FROM events e JOIN event_channels c ON c.no=e.no WHERE c.channel=? AND e.detail_state='pending' AND e.detail_due<=? ORDER BY e.published DESC,e.no DESC LIMIT 1`, channels[i].key, now.UnixNano()).Scan(&no)
					if err == nil {
						if err := s.fetchDetail(ctx, no); err == nil {
							detailRotation = (i + 1) % len(channels)
						}
						worked = true
						break
					} else if !errors.Is(err, sql.ErrNoRows) {
						return err
					}
				}
			}
			preferRepair = !preferRepair
		}
		if worked {
			continue
		}
		next := latestDue[0]
		for _, d := range latestDue {
			if d.Before(next) {
				next = d
			}
		}
		if err := s.wait(ctx, next.Sub(s.now())); err != nil {
			return err
		}
	}
	return ctx.Err()
}
