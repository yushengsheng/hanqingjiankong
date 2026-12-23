package monitor

import (
	"context"
	"time"
)

// Deliver is called by a dedicated worker; it cannot stall price collection.
func (m *Monitor) Deliver(ctx context.Context, now time.Time) error {
	if m.opt.DryRun || len(m.opt.Rules) == 0 {
		return nil
	}
	deliveryAt := checkedTime(now)
	jobs, err := m.opt.Store.Due(ctx, deliveryAt, 20)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		at := checkedTime(now)
		if j.Attempts >= m.opt.MaxAttempts {
			if err = m.opt.Store.FinishAttempt(ctx, j.Event.ID, "failed", at, "attempt limit reached; previous send may be ambiguous"); err != nil {
				return err
			}
			continue
		}
		claimed, e := m.opt.Store.BeginAttempt(ctx, j.Event.ID, at, m.opt.MaxAttempts)
		if e != nil {
			return e
		}
		if !claimed {
			continue
		}
		e = m.opt.Sender.Send(ctx, j.Event)
		if e == nil {
			// Once accepted, shutdown must not leave the event eligible for another send.
			finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			err = m.opt.Store.FinishAttempt(finish, j.Event.ID, "accepted", at, "")
			cancel()
			m.opt.Logger.Info("Webhook 已接受（不代表电话拨通）", "event_id", j.Event.ID)
		} else {
			status := "failed"
			next := at
			if j.Attempts+1 < m.opt.MaxAttempts && m.opt.Retryable(e) {
				next = at.Add(m.opt.RetryInterval * time.Duration(1<<j.Attempts))
				if next.Before(j.Event.ExpiresAt) {
					status = "pending"
				}
			}
			// Do not persist arbitrary sender errors; URLs or authorization values may be embedded.
			err = m.opt.Store.FinishAttempt(ctx, j.Event.ID, status, next, "webhook send failed; acceptance may be ambiguous")
			m.opt.Logger.Error("Webhook 发送失败", "event_id", j.Event.ID, "status", status)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
