package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
	watchruntime "marketwatch/internal/runtime"
	"marketwatch/internal/webpanel"
)

var Version = "v0.10.1"

// Run is the command entry point. It never installs services or makes test calls.
func Run(ctx context.Context, args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("market-watch", flag.ContinueOnError)
	fs.SetOutput(errOut)
	path := fs.String("config", "config.yaml", "YAML 配置文件")
	once := fs.Bool("once", false, "采集并判断一轮后退出，实盘模式可能发送 Webhook")
	check := fs.Bool("check", false, "仅校验配置，不采集、不发送")
	dry := fs.Bool("dry-run", false, "强制只记录告警，不发送 Webhook")
	version := fs.Bool("version", false, "输出版本")
	listen := fs.String("listen", "", "启动配置面板，例如127.0.0.1:18724")
	behindProxy := fs.Bool("behind-proxy", false, "仅本机HTTP后端，信任本机Nginx覆盖的HTTPS和客户端IP头")
	tlsCert := fs.String("tls-cert", "data/panel-cert.pem", "HTTPS证书路径")
	tlsKey := fs.String("tls-key", "data/panel-key.pem", "HTTPS私钥路径")
	authFile := fs.String("auth-file", "data/panel-auth.json", "登录哈希文件")
	stateFile := fs.String("state-file", "data/panel-state.json", "面板管理状态文件，配合 --check 显式指定可在升级前校验已保存配置")
	initSetup := fs.Bool("init-setup", false, "生成私有一次性网页设置令牌，不生成密码或证书")
	setupFile := fs.String("setup-file", "data/panel-setup.json", "私有一次性网页设置文件")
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
		if *listen != "" || *once || *check || *dry || *version {
			fmt.Fprintln(errOut, "--init-setup不与其他运行模式混用")
			return 2
		}
		if err := webpanel.ProvisionSetup(*authFile, *setupFile); err != nil {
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
	cfg, err := config.Load(*path)
	if err != nil {
		fmt.Fprintf(errOut, "配置无效：%v\n", err)
		return 2
	}
	checkPanel := false
	if *check {
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "state-file" {
				checkPanel = true
			}
		})
	}
	if *listen != "" || checkPanel {
		if *once || (*check && *listen != "") || *dry {
			fmt.Fprintln(errOut, "面板模式不与once/check/dry-run参数混用，请在面板设置演练开关")
			return 2
		}
		if *stateFile == "" {
			fmt.Fprintln(errOut, "面板状态文件路径不能为空")
			return 2
		}
		var secrets map[string]string
		cfg, secrets, err = webpanel.LoadManaged(*stateFile, cfg)
		if err != nil {
			fmt.Fprintln(errOut, "面板保存配置无效")
			return 1
		}
		if checkPanel {
			if err := watchruntime.CheckPanel(cfg, *path, secrets); err != nil {
				fmt.Fprintln(errOut, "面板监控配置无效，请检查通知渠道和已保存的设置")
				return 2
			}
			fmt.Fprintln(out, "面板配置有效，未打开数据库或启动监控")
			return 0
		}
		return serveWeb(ctx, cfg, secrets, *path, *stateFile, *authFile, *tlsCert, *tlsKey, *listen, out, errOut, *behindProxy, *setupFile)
	}
	if *dry {
		cfg.DryRun = true
	}
	plan, err := watchruntime.PrepareCommand(cfg, *path)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	if *check {
		fmt.Fprintf(out, "配置有效，%d 条规则，dry_run=%t，未访问行情或调用 Webhook\n", len(cfg.Rules), cfg.DryRun)
		return 0
	}
	logger := slog.New(slog.NewJSONHandler(errOut, nil))
	encode := json.NewEncoder(out)
	ok := true
	err = plan.Run(ctx, logger, Version, *once, func(results []monitor.Result, observed []monitor.Observation) {
		if len(cfg.Rules) == 0 {
			for _, q := range observed {
				if err := encode.Encode(q); err != nil {
					ok = false
					return
				}
			}
		}
		for _, r := range results {
			if err := encode.Encode(r); err != nil {
				ok = false
				return
			}
			if r.Status != "observed" && r.Status != "triggered" {
				ok = false
			}
		}
	})
	if errors.Is(err, watchruntime.ErrDelivery) {
		logger.Error(err.Error())
		return 1
	}
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if *once && !ok {
		return 1
	}
	return 0
}
