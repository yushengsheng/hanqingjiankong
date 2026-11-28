package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
	"marketwatch/internal/monitor"
	watchruntime "marketwatch/internal/runtime"
	"marketwatch/internal/store"
	"marketwatch/internal/webhook"
	"marketwatch/internal/webpanel"
)

var Version = "v0.9.0"

// Run is the command entry point. It never installs services or makes test calls.
func Run(ctx context.Context, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("market-watch", flag.ContinueOnError)
	fs.SetOutput(errOut)
	path := fs.String("config", "config.yaml", "YAML 配置文件")
	once := fs.Bool("once", false, "采集并判断一轮后退出（live 模式可能触发电话）")
	check := fs.Bool("check", false, "仅校验配置，不采集、不发送")
	dry := fs.Bool("dry-run", false, "强制只记录告警，不发送 Webhook")
	version := fs.Bool("version", false, "输出版本")
	listen := fs.String("listen", "", "启动配置面板，例如127.0.0.1:18724")
	behindProxy := fs.Bool("behind-proxy", false, "仅本机HTTP后端，信任本机Nginx覆盖的HTTPS和客户端IP头")
	tlsCert := fs.String("tls-cert", "data/panel-cert.pem", "HTTPS证书路径")
	tlsKey := fs.String("tls-key", "data/panel-key.pem", "HTTPS私钥路径")
	authFile := fs.String("auth-file", "data/panel-auth.json", "登录哈希文件")
	stateFile := fs.String("state-file", "data/panel-state.json", "面板管理状态文件")
	initWeb := fs.Bool("init-web", false, "生成首次面板密码和IP证书，不覆盖已有文件")
	initSetup := fs.Bool("init-setup", false, "生成私有一次性网页设置令牌，不生成密码或证书")
	setupFile := fs.String("setup-file", "data/panel-setup.json", "私有一次性网页设置文件")
	publicIP := fs.String("public-ip", "", "首次生成TLS证书所用的服务器IP")
	credentialsFile := fs.String("credentials-file", "data/panel-login.json", "首次密码文件（权限600）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errOut, "不支持的位置参数")
		return 2
	}
	if *initSetup {
		if *initWeb || *listen != "" || *once || *check || *dry || *version {
			fmt.Fprintln(errOut, "--init-setup不与其他运行模式混用")
			return 2
		}
		if err := ProvisionSetup(*authFile, *setupFile); err != nil {
			fmt.Fprintln(errOut, "网页设置初始化失败：", err)
			return 2
		}
		fmt.Fprintln(out, "一次性网页设置文件：", *setupFile)
		return 0
	}

	if *version {
		fmt.Fprintln(out, Version)
		return 0
	}
	if *initWeb {
		if err := ProvisionWeb(*authFile, *tlsCert, *tlsKey, *credentialsFile, *publicIP); err != nil {
			fmt.Fprintln(errOut, "面板初始化失败：", err)
			return 1
		}
		fmt.Fprintln(out, "面板初始化完成；首次密码已写入权限600的本地文件，未打印到日志")
		return 0
	}
	cfg, err := config.Load(*path)
	if err != nil {
		fmt.Fprintf(errOut, "配置无效：%v\n", err)
		return 2
	}
	if *listen != "" {
		if *once || *check || *dry {
			fmt.Fprintln(errOut, "面板模式不与once/check/dry-run参数混用，请在面板设置演练开关")
			return 2
		}
		var secrets map[string]string
		cfg, secrets, err = webpanel.LoadManaged(*stateFile, cfg)
		if err != nil {
			fmt.Fprintln(errOut, "面板保存配置损坏，拒绝静默回退")
			return 1
		}
		return serveWebWithSpotDirectory(ctx, cfg, secrets, *path, *stateFile, *authFile, *tlsCert, *tlsKey, *listen, out, errOut, extreme.NewSpotDirectory(nil), *behindProxy, *setupFile)
	}
	if *dry {
		cfg.DryRun = true
	}
	// Relative data paths are relative to the config, not the shell working directory.
	if !filepath.IsAbs(cfg.Database) {
		abs, e := filepath.Abs(*path)
		if e != nil {
			fmt.Fprintln(errOut, "配置路径无法解析")
			return 2
		}
		cfg.Database = filepath.Join(filepath.Dir(abs), cfg.Database)
	}
	if cfg.DryRun {
		cfg.Database += ".dry-run"
	}
	client := &http.Client{Timeout: cfg.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	feeds, observations := watchruntime.BuildFeeds(cfg, client, os.Getenv)
	var sender monitor.Sender
	if !cfg.DryRun && len(cfg.Rules) > 0 {
		if cfg.Alerts != nil {
			sender, err = watchruntime.PrepareNamedSender(cfg, os.Getenv)
			if err != nil {
				fmt.Fprintln(errOut, "已命名Webhook配置无效或缺少对应地址")
				return 2
			}
		} else {
			raw := os.Getenv(cfg.Webhook.URLEnv)
			if raw == "" {
				fmt.Fprintln(errOut, "Webhook 环境变量未设置；为防误操作，live 模式拒绝启动")
				return 2
			}
			headers := map[string]string{}
			if v := os.Getenv(cfg.Webhook.HeadersEnv); v != "" {
				if err = json.Unmarshal([]byte(v), &headers); err != nil {
					fmt.Fprintln(errOut, "Webhook 请求头环境变量必须是 JSON 字符串映射")
					return 2
				}
			}
			sender, err = webhook.New(raw, headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP)
			if err != nil {
				fmt.Fprintln(errOut, "Webhook 配置无效（URL 或请求头不安全）")
				return 2
			}
		}
	}
	if *check {
		fmt.Fprintf(out, "配置有效：%d 条规则，dry_run=%t；未访问行情或调用 Webhook\n", len(cfg.Rules), cfg.DryRun)
		return 0
	}
	if err = os.MkdirAll(filepath.Dir(cfg.Database), 0700); err != nil {
		fmt.Fprintln(errOut, "数据目录不可用")
		return 1
	}
	lock, err := os.OpenFile(cfg.Database+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		fmt.Fprintln(errOut, "进程锁无法打开")
		return 1
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Fprintln(errOut, "相同数据库已有监控进程运行，拒绝重复启动")
		return 1
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	db, err := store.Open(cfg.Database)
	if err != nil {
		fmt.Fprintln(errOut, "数据库打开失败")
		return 1
	}
	defer db.Close()
	logger := slog.New(slog.NewJSONHandler(errOut, nil))
	m, err := monitor.New(monitor.Options{Store: db, Rules: cfg.Rules, Feeds: feeds, Watchlist: watchruntime.ConfigWatchlist(cfg), ObservationFeeds: observations, Sender: sender, DryRun: cfg.DryRun, TTL: cfg.Webhook.TTL, HistoryRetention: cfg.HistoryRetention, RequestTimeout: cfg.RequestTimeout, RetryInterval: cfg.Webhook.RetryInterval, MaxAttempts: cfg.Webhook.MaxAttempts, Retryable: webhook.Retryable, Logger: logger})
	if err != nil {
		fmt.Fprintln(errOut, "监控初始化失败")
		return 1
	}
	logger.Info("行情监控启动", "version", Version, "rules", len(cfg.Rules), "dry_run", cfg.DryRun, "poll_interval", cfg.PollInterval.String())
	workerCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, runner := range watchruntime.RunnableFeeds(feeds, observations) {
		wg.Add(1)
		go func(runner watchruntime.FeedRunner) {
			defer wg.Done()
			if e := runner.Run(workerCtx); e != nil && workerCtx.Err() == nil {
				logger.Error("market stream stopped")
			}
		}(runner)
	}
	defer func() { cancel(); wg.Wait() }()
	encode := json.NewEncoder(out)
	tick := func() bool {
		results := m.Tick(workerCtx, time.Now().UTC())
		observed := m.Observe(workerCtx, time.Now().UTC())
		if len(cfg.Rules) == 0 {
			for _, q := range observed {
				if err = encode.Encode(q); err != nil {
					return false
				}
			}
		}
		bad := false
		for _, r := range results {
			if err = encode.Encode(r); err != nil {
				return false
			}
			switch r.Status {
			case "observed", "triggered":
			default:
				bad = true
			}
		}
		return !bad
	}
	if *once {
		ok := tick()
		if err = m.Deliver(ctx, time.Now().UTC()); err != nil {
			logger.Error("发送队列处理失败")
			return 1
		}
		if !ok {
			return 1
		}
		return 0
	}
	if !cfg.DryRun {
		wg.Add(1)
		go func() {
			defer wg.Done()
			timer := time.NewTicker(time.Second)
			defer timer.Stop()
			for {
				select {
				case <-workerCtx.Done():
					return
				case <-timer.C:
					if e := m.Deliver(workerCtx, time.Now().UTC()); e != nil && workerCtx.Err() == nil {
						logger.Error("发送队列处理失败")
					}
				}
			}
		}()
	}
	timer := time.NewTicker(cfg.PollInterval)
	defer timer.Stop()
	tick()
	for {
		select {
		case <-ctx.Done():
			logger.Info("行情监控已停止")
			return 0
		case <-timer.C:
			tick()
		}
	}
}
