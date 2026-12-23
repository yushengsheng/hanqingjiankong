package runtime

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
)

// PrepareCommand validates CLI configuration without creating files or
// contacting providers. It never loads managed panel destinations.
func PrepareCommand(cfg config.Config, configPath string) (*Plan, error) {
	if !filepath.IsAbs(cfg.Database) {
		abs, err := filepath.Abs(configPath)
		if err != nil {
			return nil, errors.New("配置路径无法解析")
		}
		configPath = abs
	}
	p, err := preparePlan(cfg, configPath, nil)
	if err != nil {
		return nil, errors.New("Webhook 配置无效或缺少对应地址")
	}
	return p, nil
}

// ErrDelivery keeps storage failure details out of CLI output.
var ErrDelivery = errors.New("发送队列处理失败")

// Run executes the standalone schedule and releases the database lock after
// streams and notification workers exit. Only the panel recovers Telegram jobs.
func (p *Plan) Run(ctx context.Context, logger *slog.Logger, version string, once bool, report func([]monitor.Result, []monitor.Observation)) error {
	g, err := p.open(nil, logger)
	if err != nil {
		return err
	}
	defer g.close()
	logger.Info("行情监控启动", "version", version, "rules", len(p.cfg.Rules), "dry_run", p.cfg.DryRun, "poll_interval", p.cfg.PollInterval.String())

	workerCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	g.startFeeds(workerCtx, &workers)
	defer func() { cancel(); workers.Wait() }()
	poll := func() { report(g.monitor.Poll(workerCtx, time.Now().UTC())) }
	if once {
		poll()
		if err := g.monitor.Deliver(ctx, time.Now().UTC()); err != nil {
			return ErrDelivery
		}
		return nil
	}
	g.startDelivery(workerCtx, &workers, ErrDelivery.Error())
	g.pollLoop(workerCtx, poll)
	logger.Info("行情监控已停止")
	return nil
}
