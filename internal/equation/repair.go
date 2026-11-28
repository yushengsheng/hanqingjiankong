package equation

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// At most 256 continuation cursors (each <=256 bytes) per active channel.
// Exhaustion pauses that repair durably; it never declares the gap complete.
const maxRepairPages = 256

type repairState struct {
	floorTime, floorNo int64
	tailTime, tailNo   int64
	visited            []string
	steps              int
	blocked            string
}

func readRepair(ctx context.Context, tx *sql.Tx, ch string) (repairState, error) {
	var r repairState
	var visited []byte
	err := tx.QueryRowContext(ctx, `SELECT floor_time,floor_no,tail_time,tail_no,visited,steps,error FROM repair_state WHERE channel=?`, ch).Scan(&r.floorTime, &r.floorNo, &r.tailTime, &r.tailNo, &visited, &r.steps, &r.blocked)
	if err == nil {
		err = json.Unmarshal(visited, &r.visited)
	}
	return r, err
}
func (r repairState) save(ctx context.Context, tx *sql.Tx, ch string) error {
	b, err := json.Marshal(r.visited)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE repair_state SET floor_time=?,floor_no=?,tail_time=?,tail_no=?,visited=?,steps=?,error=? WHERE channel=?`, r.floorTime, r.floorNo, r.tailTime, r.tailNo, b, r.steps, r.blocked, ch)
	return err
}
func newerPair(at, an, bt, bn int64) bool { return at > bt || at == bt && an > bn }
func pageTail(p page) (int64, int64) {
	if len(p.Items) == 0 {
		return 0, 0
	}
	w := p.Items[len(p.Items)-1]
	t, _ := time.Parse(time.RFC3339Nano, w.Time)
	return t.UnixNano(), w.No
}
func (r *repairState) start(p page) {
	r.tailTime, r.tailNo = pageTail(p)
	r.visited = []string{p.NextCursor}
	r.steps = 0
	r.blocked = ""
}
func (r repairState) guard(p page) error {
	if r.blocked != "" {
		return errRepairLoop
	}
	if len(p.Items) > 0 && r.tailNo != 0 {
		t, _ := time.Parse(time.RFC3339Nano, p.Items[0].Time)
		if !newerPair(r.tailTime, r.tailNo, t.UnixNano(), p.Items[0].No) {
			return errRepairLoop
		}
	}
	if p.NextCursor != "" {
		for _, c := range r.visited {
			if c == p.NextCursor {
				return errRepairLoop
			}
		}
	}
	return nil
}

func (s *Service) pauseRepair(ctx context.Context, ch string, reason error) error {
	_, err := s.db.ExecContext(ctx, `UPDATE repair_state SET error=? WHERE channel=?`, collectionError(reason), ch)
	if err != nil {
		return err
	}
	return reason
}
