package app

import (
	"context"
	"crypto/tls"

	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/diagnostics"
	"marketwatch/internal/equation"
	"marketwatch/internal/extreme"
	watchruntime "marketwatch/internal/runtime"
	"marketwatch/internal/webpanel"
)

func startEquationCollector(ctx context.Context, statePath string, logger *slog.Logger) (func(context.Context, string, string, int) (any, error), func()) {
	service, err := equation.New(statePath + ".equation.db")
	if err != nil {
		logger.Warn("方程式异动初始化失败，原监控继续运行")
		return func(context.Context, string, string, int) (any, error) { return equation.Unavailable(), nil }, func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := service.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("方程式异动采集已降级，原监控继续运行")
		}
	}()
	return func(ctx context.Context, ch, before string, limit int) (any, error) {
		return service.Snapshot(ctx, ch, before, limit)
	}, func() { _ = service.Close(); <-done }
}

func newDiagnosticsReader(configPath string) func(context.Context, config.Config) diagnostics.Snapshot {
	// The Telegram worker belongs to this installed project, not a configurable HTTP target.
	telegramPath := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		telegramPath = filepath.Join(home, ".local", "state", "market-watch-telegram", "state.db")
	}
	collector := diagnostics.New(telegramPath)
	return func(ctx context.Context, cfg config.Config) diagnostics.Snapshot {
		path := cfg.Database
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(configPath), path)
		}
		if path != "" && cfg.DryRun {
			path += ".dry-run"
		}
		snapshot := collector.Get(ctx, path)
		snapshot.Version = Version
		return snapshot
	}
}

func serveWeb(ctx context.Context, cfg config.Config, secrets map[string]string, configPath, statePath, authPath, certPath, keyPath, listen string, out, errOut io.Writer, proxyMode ...bool) int {
	return serveWebWithSpotDirectory(ctx, cfg, secrets, configPath, statePath, authPath, certPath, keyPath, listen, out, errOut, nil, len(proxyMode) > 0 && proxyMode[0])
}

func serveWebWithSpotDirectory(ctx context.Context, cfg config.Config, secrets map[string]string, configPath, statePath, authPath, certPath, keyPath, listen string, out, errOut io.Writer, spotDirectory *extreme.SpotDirectory, behindProxy bool, setupFiles ...string) int {
	if _, _, err := net.SplitHostPort(listen); err != nil {
		fmt.Fprintln(errOut, "监听地址应为IP:端口")
		return 2
	}
	if behindProxy {
		host, _, _ := net.SplitHostPort(listen)
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			fmt.Fprintln(errOut, "反向代理模式必须只监听本机IP")
			return 2
		}
	}
	setupPath := "data/panel-setup.json"
	if len(setupFiles) > 0 {
		setupPath = setupFiles[0]
	}
	var err error
	var pair tls.Certificate
	if !behindProxy {
		pair, err = tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			fmt.Fprintln(errOut, "HTTPS证书或私钥不可用")
			return 2
		}
	}
	logger := slog.New(slog.NewJSONHandler(errOut, nil))
	// Validate the panel and acquire its listener before taking the database lock.
	// These callbacks are reachable only after controller.New succeeds and Serve starts.
	var controller *watchruntime.Controller
	var equationEvents func(context.Context, string, string, int) (any, error)
	panel, err := webpanel.NewSetupRouter(webpanel.SetupOptions{AuthPath: authPath, SetupPath: setupPath, TrustLoopbackProxy: behindProxy, Factory: func(auth webpanel.Auth) (http.Handler, error) {
		return webpanel.New(webpanel.Options{Config: cfg, StatePath: statePath, Auth: auth, Secrets: secrets, TrustLoopbackProxy: behindProxy,
			Apply: func(next config.Config, values map[string]string, commit func() error) error {
				return controller.Apply(next, values, commit)
			},
			Status:      func() any { return controller.Status() },
			Diagnostics: newDiagnosticsReader(configPath),
			EquationEvents: func(ctx context.Context, ch, before string, limit int) (any, error) {
				if equationEvents == nil {
					return equation.Unavailable(), nil
				}
				return equationEvents(ctx, ch, before, limit)
			},
			StockSymbols: func(q string, offset, limit int) any { return controller.StockSymbols(q, offset, limit) },
			SpotSymbols:  func(q string, offset, limit int) any { return controller.SpotSymbols(q, offset, limit) },
		})
	}})
	if err != nil {
		fmt.Fprintln(errOut, "配置面板初始化失败")
		return 1
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		fmt.Fprintln(errOut, "端口监听失败，地址占用或权限不足")
		return 1
	}
	defer listener.Close()
	controller, err = watchruntime.New(cfg, configPath, secrets, logger, out)
	if err != nil {
		fmt.Fprintln(errOut, "监控初始化失败，请检查配置、凭据和数据目录")
		return 1
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := controller.EnableStockRadar(statePath+".binance-stock-prices.json", panel.BinanceCatalogCredential, statePath+".stock-market-caps.json"); err != nil {
		cancel()
		_ = controller.Run(workerCtx)
		fmt.Fprintln(errOut, "美股极端监控初始化失败")
		return 1
	}
	if spotDirectory != nil {
		if err := controller.EnableSpotDirectory(spotDirectory); err != nil {
			cancel()
			_ = controller.Run(workerCtx)
			fmt.Fprintln(errOut, "现货极端监控目录初始化失败")
			return 1
		}
	}
	equationCallback, closeEquation := startEquationCollector(workerCtx, statePath, logger)
	equationEvents = equationCallback
	defer closeEquation()
	server := &http.Server{Handler: panel, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}}
	controllerDone := make(chan error, 1)
	serverDone := make(chan error, 1)
	go func() { controllerDone <- controller.Run(workerCtx) }()
	var httpListener net.Listener = listener
	if !behindProxy {
		httpListener = tls.NewListener(listener, server.TLSConfig)
	}
	go func() { serverDone <- server.Serve(httpListener) }()
	logger.Info("配置面板已监听", "listen", listen, "behind_proxy", behindProxy, "dry_run", cfg.DryRun)
	code := 0
	record := func(err error) {
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, context.Canceled) {
			logger.Error("服务异常停止")
			code = 1
		}
	}
	select {
	case <-ctx.Done():
	case err = <-controllerDone:
		record(err)
		controllerDone = nil
	case err = <-serverDone:
		record(err)
		serverDone = nil
	}
	cancel()
	shutdownCtx, done := context.WithTimeout(context.Background(), 15*time.Second)
	defer done()
	if err = shutdownWeb(shutdownCtx, server, controllerDone, serverDone); err != nil {
		logger.Error("服务停止失败或超时")
		code = 1
	}
	return code
}

// shutdownWeb waits for each started component, never substituting HTTP server
// completion for runtime cleanup. Buffered completion channels allow workers to
// finish safely even if a caller's shutdown deadline expires first.
func shutdownWeb(ctx context.Context, server *http.Server, controllerDone, serverDone <-chan error) error {
	result := server.Shutdown(ctx)
	if result != nil {
		// Shutdown leaves active connections open on deadline; do not leak them.
		_ = server.Close()
	}
	for controllerDone != nil || serverDone != nil {
		select {
		case err := <-controllerDone:
			if err != nil && !errors.Is(err, context.Canceled) {
				result = errors.Join(result, err)
			}
			controllerDone = nil
		case err := <-serverDone:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				result = errors.Join(result, err)
			}
			serverDone = nil
		case <-ctx.Done():
			return errors.Join(result, ctx.Err())
		}
	}
	return result
}
