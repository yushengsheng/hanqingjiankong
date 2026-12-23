package runtime

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"syscall"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/store"
	"marketwatch/internal/telegram"
	"marketwatch/internal/webhook"
)

// DatabasePath selects the same store for the controller, CLI and diagnostics.
func DatabasePath(cfg config.Config, configPath string) string {
	path := cfg.Database
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(configPath), path)
	}
	if cfg.DryRun {
		path += ".dry-run"
	}
	return path
}

// Plan is a validated configuration with no open databases, locks or workers.
type Plan struct {
	cfg     config.Config
	path    string
	secrets map[string]string
	sender  monitor.Sender
	tg      telegram.Settings
}

func preparePlan(cfg config.Config, configPath string, secrets map[string]string) (*Plan, error) {
	p := &Plan{cfg: cfg, path: DatabasePath(cfg, configPath), secrets: cloneValues(secrets), tg: telegram.FromSecrets(secrets)}
	if err := p.tg.Validate(); err != nil {
		return nil, errors.New("invalid Telegram configuration")
	}
	if !cfg.DryRun && len(cfg.Rules) > 0 {
		sender, err := PrepareNamedSender(cfg, func(name string) string {
			if value, exists := secrets[name]; exists {
				return value
			}
			return os.Getenv(name)
		})
		if err != nil {
			return nil, err
		}
		p.sender = sender
	}
	return p, nil
}

// CheckPanel runs the same routing checks as a web generation, without
// opening the database, acquiring its lock or starting any workers.
func CheckPanel(cfg config.Config, configPath string, secrets map[string]string) error {
	_, err := preparePlan(cfg, configPath, secrets)
	return err
}

type generation struct {
	*Plan
	db            *store.Store
	lock          *os.File
	monitor       *monitor.Monitor
	cancel        context.CancelFunc
	done          chan struct{}
	runners       []FeedRunner
	telegramRoute string
	sendTelegram  func(context.Context, model.Event) model.TelegramResult
	logger        *slog.Logger
	logged        map[string]loggedResult
}

func (p *Plan) open(active *generation, logger *slog.Logger) (*generation, error) {
	cfg := p.cfg
	client := &http.Client{Timeout: cfg.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	feeds := BuildFeeds(cfg, client)
	g := &generation{Plan: p, logger: logger, runners: RunnableFeeds(feeds)}
	if active != nil && active.path == p.path {
		// The active generation owns this handle until Apply commits.
		g.db = active.db
	} else if err := g.openDatabase(); err != nil {
		return nil, err
	}
	if !cfg.DryRun && p.tg.Active() {
		g.telegramRoute = p.tg.Route()
		g.sendTelegram = telegram.New(p.tg).Send
	}
	g.db = g.db.WithTelegram(g.telegramRoute)
	m, err := monitor.New(monitor.Options{
		Store: g.db, Rules: cfg.Rules, Feeds: feeds, Watchlist: ConfigWatchlist(cfg),
		Sender: p.sender, DryRun: cfg.DryRun, Logger: logger,
		HistoryRetention: cfg.HistoryRetention, RequestTimeout: cfg.RequestTimeout,
		TTL: cfg.Webhook.TTL, RetryInterval: cfg.Webhook.RetryInterval,
		MaxAttempts: cfg.Webhook.MaxAttempts, Retryable: webhook.Retryable,
	})
	if err != nil {
		g.close()
		return nil, errors.New("监控初始化失败")
	}
	g.monitor = m
	return g, nil
}

func (g *generation) openDatabase() error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0700); err != nil {
		return errors.New("数据目录不可用")
	}
	lock, err := os.OpenFile(g.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("进程锁无法打开")
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return errors.New("相同数据库已有监控进程运行，拒绝重复启动")
	}
	g.lock = lock
	g.db, err = store.Open(g.path)
	if err != nil {
		g.close()
		if errors.Is(err, store.ErrAmbiguousPath) {
			return store.ErrAmbiguousPath
		}
		return errors.New("数据库打开失败")
	}
	return nil
}

func (g *generation) close() {
	if g.lock != nil {
		if g.db != nil {
			_ = g.db.Close()
		}
		_ = syscall.Flock(int(g.lock.Fd()), syscall.LOCK_UN)
		_ = g.lock.Close()
	}
}
