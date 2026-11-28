# 行情监控 · Market Watch

轻量行情观察与告警服务：Go 后端、SQLite 存储、中文网页，以及独立 Telegram 通知脚本。

当前版本：**v0.9.1**（新增方程式异动采集与展示，不发送该来源通知）。不包含生产配置或运行数据。完整新手教程见 **[一键安装使用指南](docs/一键安装使用指南.md)**，版本与构建记录见 [docs/VERSION.md](docs/VERSION.md)。

## Linux 一行安装、升级、卸载

支持 Debian/Ubuntu + systemd，amd64/arm64；需要 sudo/root、curl、Python 3.9+。首次申请可信证书通常还需开放公网TCP80，面板端口由命令末尾指定。安装器不修改防火墙或云安全组，不支持自动接管既有手工部署。

**安装（最后的 `18723` 换成你的端口）：**

```sh
bash -c 'f=$(mktemp) && trap "rm -f \"$f\"" EXIT && curl -fsSL https://raw.githubusercontent.com/yushengsheng/hanqingjiankong/main/install.sh -o "$f" && sudo bash "$f" "$@"' -- 18723
```

**升级（保留原端口、密码、配置和数据）：**

```sh
bash -c 'f=$(mktemp) && trap "rm -f \"$f\"" EXIT && curl -fsSL https://raw.githubusercontent.com/yushengsheng/hanqingjiankong/main/update.sh -o "$f" && sudo bash "$f" "$@"' --
```

**卸载（默认保留数据，`--purge` 需终端再次确认）：**

```sh
bash -c 'f=$(mktemp) && trap "rm -f \"$f\"" EXIT && curl -fsSL https://raw.githubusercontent.com/yushengsheng/hanqingjiankong/main/uninstall.sh -o "$f" && sudo bash "$f" "$@"' --
```

命令先完整下载成功再执行，不使用 `curl | bash`。安装后终端显示一次性设置链接，在网页上自行设置账号和密码，**没有默认密码**；链接不要分享。后台使用可信HTTPS，密码只保存加盐哈希。root用户可把`sudo bash`改成`bash`。

默认演练、空自选、无通知目标；Telegram消费者需另行配置，不能把“已安装”当成“通知已送达”。证书签发/续期依赖目标网络与CA；已有证书可复用且不夺取其管理权。详见教程中的前置条件、文件路径、备份与故障处理。

## 功能

- **自选观察**：数字货币和币安 Stocks 美股；逐标的配置滚动窗口与通知条件。
- **极端行情**：币安数字货币现货／合约榜、币安 Stocks 美股榜，市场和价格来源分开。
- **目录与参考价**：美股目录的实时买一、限速查询快照及历史价格；自选缺少实时报价时可显示目录参考价。
- **通知**：普通警报按配置使用 Webhook／Telegram；极端通知使用 Telegram。目标级限流、未知结果防重放与持续异常提示。
- **安全配置**：登录、CSRF、同源检查、只写凭据、保存后读回；页面绝对时间显示北京时间。
- **方程式异动**：独立采集短时价格异动、数字货币重大行情、美股重大行情；原文与事件详情、北京时间、筛选与分页，仅展示不发送通知。见 [使用说明](docs/方程式异动.md)。
- **运行诊断**：只读查看队列、限流、数据接收与窗口样本；面板状态支持精简视图和 gzip。

## 数据边界

- Stocks 现金股票、数字货币现货和合约不是同一产品，不相互替代。
- 自选的买一快照／历史参考价**仅展示，不用于警报**。查询时间不是报价源时间。
- 美股榜优先使用合格实时买一；该窗口买一双侧都无合格结果时，整体回退原始价格榜。两侧不混用，原告警价格源不因此改变。
- 没有新鲜报价或真实同源基准时榜单会空，不用快照或旧价填充实时排行；连接正常不等于报价新鲜。
- 数据访问、交易时段和覆盖取决于上游产品、具体标的与权限。此项目不下单、转账或提现。

## 构建

需要 Go **1.27 或更新版本**与 Python 3。生产网页不需要 Node.js、npm 或第三方前端框架。

```sh
# 在仓库根目录执行
python3 scripts/build_frontend.py --check
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags='-s -w -X marketwatch/internal/app.Version=v0.9.1' \
  -o bin/market-watch ./cmd/market-watch
./bin/market-watch --version
./bin/market-watch --config config.example.yaml --check
```

`--check` 只验证配置，不采集行情或发送通知。显式设置构建版本，避免源码中的开发默认版本被误认为发布版本。

## 手工构建的配置与启动（高级／旧方式）

普通用户请使用上面的一键安装和首次网页设置流程。以下 `--init-web` 是保留的旧兼容方式，会生成初始凭据，不是一键安装流程。

1. 将 `config.example.yaml` 复制为本地 `config.yaml`，按需求编辑；示例默认 `dry_run: true`。
2. 需要网页时先初始化本地登录文件；`--public-ip` 使用自己的服务器 IP，不填写协议或端口：

   ```sh
   ./bin/market-watch --init-web --public-ip YOUR_SERVER_IP
   ```

   初次凭据写入 `data/panel-login.json`，权限为600，不打印到日志。不要提交、转发该文件。
3. 推荐由 Nginx 提供可信 HTTPS，并将应用限制在回环地址：

   ```sh
   ./bin/market-watch --config config.yaml \
     --listen 127.0.0.1:18724 --behind-proxy
   ```

   `--behind-proxy` 只适用于受信本机代理。代理必须覆盖 `Host`、`X-Real-IP`、`X-Forwarded-For` 和 `X-Forwarded-Proto`，外部只开放 HTTPS；不要公开后端端口。初始化生成的自签证书不等于浏览器可信证书。

也可不用网页运行 `./bin/market-watch --config config.yaml`。真实模式可能触发 Webhook、电话或 Telegram，先保持演练模式；不要为了测试启动第二个生产消费者。

币安 Stocks 全目录需要在网页填写有相应读取权限的 API Key。密钥、Webhook 地址与 Telegram 凭据只保存在私有配置，不应写入源码。通知队列细节见 [scripts/NOTIFICATION-QUEUE.md](scripts/NOTIFICATION-QUEUE.md)。

## 测试

```sh
python3 scripts/build_frontend.py --check
go test ./...
go vet ./...
python3 -B -m unittest discover -s tests -p 'test_*.py'

# 前端 DOM 测试：仅开发环境需要 Node.js / npm
npm install --prefix tests/frontend --ignore-scripts
npm --prefix tests/frontend run check
npm --prefix tests/frontend test
```

真实 Chromium 测试另需 `playwright-core` 和 Google Chrome，说明见 [tests/frontend/README.md](tests/frontend/README.md)。测试使用合成数据与回环端点；不应使用生产凭据或发送真实通知。

## 目录

- `cmd/`：命令入口。
- `internal/`：行情、规则、SQLite、运行时与网页后端。
- `frontend/`：按职责拆分的前端源码；修改后运行 `python3 scripts/build_frontend.py`。
- `internal/webpanel/assets/`：网页与已提交的单文件 JS 产物；不要只修改生成的 `app.js`。
- `scripts/`：前端构建器与通知消费者。
- `tests/`：Python、DOM 与浏览器回归。

## GitHub 与运行环境

此仓库默认分支为当前行情监控项目；一键安装只使用正式版本标签和Release安装包，不使用历史旧项目。GitHub发布不会自动修改或重启已存在的手工部署；管理器仅管理自身带身份标记的新安装。

仓库不包含真实 `config.yaml`、`.env`、登录文件、API Key、数据库、证书私钥、日志、构建程序或私有备份。数据库备份与恢复、生产部署应另行管理；不要用 `git pull` 覆盖私密运行目录。
