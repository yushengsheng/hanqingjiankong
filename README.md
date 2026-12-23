# 行情监控 · Market Watch

行情监控提供币安数字货币和美股报价，支持逐标的警报、Webhook 和 Telegram 同步。Go 服务内置中文网页，使用 SQLite 保存行情和通知记录。

**v0.10.1** 仅监控自选标的。下方一键安装命令下载 GitHub 上的已发布版本。详见[一键安装使用指南](docs/一键安装使用指南.md)和[版本与构建记录](docs/VERSION.md)。

> **从 v0.9.1 或更早的版本升级前，请先备份并核对配置。** 新版使用逐标的警报和具名 Webhook，不会自动转换旧共享策略、券商接口或已保存的旧面板设置。请先阅读[升级注意事项](docs/一键安装使用指南.md)，对照[新版配置示例](config.example.yaml)核对。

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

新装默认使用演练模式，自选和通知渠道为空。证书签发/续期依赖目标网络与CA；已有证书可复用且不夺取其管理权。详见教程中的前置条件、文件路径、备份与故障处理。

## 功能

- **行情表**默认按估算市值排列币安 USDT 现货。可按名称或代码搜索，点击星标加入自选，点击铃铛设置 Webhook 警报。美股切换后按代码添加。
- 页面约每 30 秒更新一次现货快照。24h 涨跌和成交额使用币安滚动统计，1h、7d 和走势取自已收盘的小时线。市值按价格乘流通量估算，灰条只对已核实发行上限的币种显示。资料缺失时保留空值，市值不可用时按成交额排列。页面浏览不改变监控采样或警报窗口。
- **美股行情**优先展示新鲜的币安买卖中间价。缺少实时报价时，服务器按当前页的公开证券代码查询 StockAnalysis 不复权日线和东方财富分时，标明美东收盘日期、延迟或过期状态。公共接口可能延迟或限频，缺少分时时仍可显示日线，缺少对应基准的涨跌幅留空。
- **自选观察**：数字货币和币安 Stocks 美股；逐标的配置滚动窗口与通知条件。
- **警报中心** 按条件查看、编辑、暂停和恢复警报，支持复制到其他标的、批量套用模板及删除所选条件。触发记录在同一页签组内。暂停或删除条件会保留自选。
- **警报抽屉** 点击行情铃铛即可选择快捷模板或自定义条件、添加渠道、保存警报。可同时保存为模板，后续修改模板不影响已建立的警报。
- **设置** 在通知渠道中管理 Webhook 和 Telegram。监控设置包含行情采集间隔、安全演练和默认渠道。默认渠道只用于新建警报，单独发送测试请求仍会真实调用接收服务。
- 「黑色星期五」位于「方程式新闻」之前，可按 AI 订阅、编程、API、创作、Agent 等分类查找优惠。只看促销可选「限时优惠」，只看直接从厂商页面提取的记录可选「官网直采」。价格、资格与库存以活动页为准。
- 网页服务初次启动即采集，之后每天北京时间 18:00 更新一次。当天已采集过就不会重复执行。Linux 部署沿用原有服务，无须常开浏览器或另设定时任务。打开和刷新页面只读取服务器缓存。过期活动自动隐藏，未更新来源的历史记录最多保留 72 小时并标记「待核实」。
- 在电脑和手机上，点击左上角的三横线按钮展开菜单。选择「添加链接」可新增外部链接，在「设置 → 外部链接」可改名、修改网址或删除自定义链接。链接保存在服务器上，支持完整的 HTTP 和 HTTPS 网址，在当前页打开。
- **安全配置**：登录、CSRF、同源检查、只写凭据、保存后读回；页面绝对时间显示北京时间。
- **系统状态** 可查看最近一轮结果，展开通知队列可分别查看 Webhook 和 Telegram 的发送情况。面板支持 gzip 压缩。

## 数据边界

- Stocks 现金股票、数字货币现货和合约不是同一产品，不相互替代。
- 只有新鲜报价和同源历史基准可参与警报判断。收盘价、分时图和币安收盘参考均不写入警报历史。采集进程停止或本机休眠期间不会补发警报。
- 数据访问、交易时段和覆盖取决于上游产品、具体标的与权限。此项目不下单、转账或提现。

## 构建

本机启动与调试见 [本地开发说明](docs/LOCAL-DEVELOPMENT.md)。

需要 Go **1.27 或更新版本**与 Python 3。生产网页不需要 Node.js、npm 或第三方前端框架。

```sh
# 在仓库根目录执行
python3 scripts/build_frontend.py --check
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -buildvcs=false \
  -ldflags='-s -w -X marketwatch/internal/app.Version=v0.10.1' \
  -o bin/market-watch ./cmd/market-watch
./bin/market-watch --version
./bin/market-watch --config config.example.yaml --check
```

`--check` 只验证配置，不采集行情或发送通知。升级预检显式传入 `--state-file` 时还会检查面板已保存的设置。

## 同步到 Telegram

1. 打开「设置 → 通知渠道」，添加 Webhook，在警报中选用该渠道。
2. 通过 [BotFather](https://t.me/BotFather) 创建机器人。私聊先向机器人发送 `/start`，群聊先将机器人加入群组并允许发消息。
3. 在 Telegram 区域填写 Bot Token 和数字 Chat ID，群组 ID 保留负号。先保存，点「发送测试」确认机器人能向对应会话发消息。即使在演练模式，确认测试也会真实发送一条 Telegram 消息。
4. 打开「启用 Telegram」，勾选「同步所有正式警报」并保存。在「设置 → 监控设置」关闭安全演练后，新触发的警报会分别发送到 Webhook 和 Telegram。

Telegram 设置由网页面板服务管理，默认关闭。只运行命令行采集时不读取面板凭据。队列和发送结果见[通知说明](scripts/NOTIFICATION-QUEUE.md)。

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

开发时可先看[架构与扩展指引](docs/ARCHITECTURE.md)，按行情、警报、通知或页面定位入口和测试。

- `cmd/`：命令入口。
- `internal/`：行情、规则、SQLite、运行时与网页后端。
- `frontend/`：按职责拆分的前端源码；修改后运行 `python3 scripts/build_frontend.py`。
- `internal/webpanel/assets/`：网页与已提交的单文件 JS 产物；不要只修改生成的 `app.js`。
- `scripts/`：前端构建器、本地开发和安装工具。
- `tests/`：Python、DOM 与浏览器回归。

## GitHub 与运行环境

此仓库默认分支为当前行情监控项目；一键安装只使用正式版本标签和Release安装包，不使用历史旧项目。GitHub发布不会自动修改或重启已存在的手工部署；管理器仅管理自身带身份标记的新安装。

仓库不包含真实 `config.yaml`、`.env`、登录文件、API Key、数据库、证书私钥、日志、构建程序或私有备份。数据库备份与恢复、生产部署应另行管理；不要用 `git pull` 覆盖私密运行目录。
