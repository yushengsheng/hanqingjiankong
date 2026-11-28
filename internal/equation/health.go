package equation

import (
	"errors"
	"time"
)

// A five-second poll may spend ten seconds per HTTP request. One minute is a
// conservative freshness ceiling, not permission to inherit a prior process's
// success. This state must remain usable when SQLite is readable but unwritable.
const healthMaxAge = time.Minute

var errRepairLoop = errors.New("上游分页循环")
var errRepairBudget = errors.New("补漏页数已达上限")

func newerTimestamp(a, b string) bool {
	at, ae := time.Parse(time.RFC3339Nano, a)
	bt, be := time.Parse(time.RFC3339Nano, b)
	return ae == nil && (be != nil || at.After(bt))
}

type channelHealth struct {
	latestSuccess time.Time
	latestError   string
	repairError   string
}

func collectionError(err error) string {
	switch {
	case errors.Is(err, errSchema):
		return "上游数据格式异常，保留原有记录"
	case errors.Is(err, errRate):
		return "上游限流或暂不可用，等待重试"
	case errors.Is(err, errRepairLoop):
		return "上游分页循环，补漏已暂停，缺口未补齐"
	case errors.Is(err, errRepairBudget):
		return "补漏页数已达上限，缺口未补齐"
	default:
		return "采集或持久化暂不可用，保留原有记录"
	}
}

func (s *Service) recordPage(ch string, repair bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.health == nil {
		s.health = make(map[string]channelHealth)
	}
	h := s.health[ch]
	message := ""
	if err != nil {
		message = collectionError(err)
	}
	if repair {
		h.repairError = message
	} else {
		h.latestError = message
		if err == nil {
			h.latestSuccess = s.now()
		}
	}
	s.health[ch] = h
}

func (s *Service) healthSnapshot() (map[string]channelHealth, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	health := make(map[string]channelHealth, len(s.health))
	for k, h := range s.health {
		health[k] = h
	}
	failure := s.detailError
	if s.workerStopped || s.closed {
		failure = "采集器已停止，原监控不受影响"
	}
	return health, failure
}

func appendStatusError(a, b string) string {
	if b == "" {
		return a
	}
	if a == "" || a == b {
		return b
	}
	return a + "；" + b
}
