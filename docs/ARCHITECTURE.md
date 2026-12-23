# 行情监控开发指引

项目沿用一个 Go 服务、一个 SQLite 数据库和一个内嵌网页。下表列出改动入口。调试命令见[本地开发](LOCAL-DEVELOPMENT.md)，页面行为及接口见[交互约定](../internal/webpanel/UI-CONTRACT.md)，脚本组织见[前端说明](../frontend/README.md)。

## 从一次编辑到一条通知

1. 页面按功能保存草稿。`frontend/01-settings-write.js` 的 `saveVerified` 提交变更，读取服务器的新版本并核对公开字段。`state.baseline` 保存核对过的版本，手动测试通知独立执行。
2. `internal/webpanel/panel.go` 负责会话、同源检查和路由。登录后的配置写入先验证会话和 CSRF，在面板锁外接收至多 128 KiB 的请求体，进锁后复核原会话和配置版本。退出后未完成的上传不能写入。`settings.go` 的 `saveCandidate` 统一校验渠道、生成待写内容并调用运行时。读请求先取当前配置，行情请求和诊断在释放面板锁后执行。
3. `internal/config` 负责业务规则。文件读取走 `Parse`，网页修改走 `PrepareSnapshot`，两者共用 `WithMarkets` 校验和复制数据。`Alerts` 是已保存的警报，`Rules` 从未暂停的条件生成。模板只在套用时复制，后续编辑模板不会改动现有警报。
4. `internal/runtime/generation.go` 的 `Plan` 准备配置，`open` 组装数据库、行情源、采集与通知。`controller.go` 管理网页保存和热更新，`command.go` 管理命令行，`workers.go` 管理后台任务。演练库和正式库的路径由 `DatabasePath` 决定。
5. `internal/monitor/poll.go` 的 `Poll` 先检查警报，再更新自选。`rules.go` 选取参考价，`observe.go` 处理列表，`quotes.go` 定义共同报价字段和校验。币安现货和美股永续只复用本轮已写入、满足所有相关时效要求的最新成交价。股票中间价使用独立的实时采样，历史只取本地合格报价。
6. `internal/store/evaluate.go` 在同一事务里更新触发状态并调用 `recordEvent`。`notifications.go` 记录事件并为正式通知入队。演练只记事件。发送发生在提交之后，Webhook 与 Telegram 各自处理重试、过期及结果。存储层只依赖项目内的 `model`，无需引用渠道客户端。

## 数据可以复用到什么时候

- `internal/refresh.Gate` 只管理同一个缓存的刷新资格。合约目录、现货行情、币种资料和通知诊断分别持有自己的实例。有效期、失败回退、重试策略仍归各自的数据源。取消排队不用等上游返回，取消读取不会把正常的诊断结果替换成故障。
- `provider.BinanceStocks` 将交易状态、最新报价和等待者放在同一标的下。单只股票的更新只唤醒该股票的等待者，连接切换仍通知所有标的。纽约交易时间使用同一时区，开盘按当地日历计算，时区加载失败仍可重试。
- `store.Open` 管理预编译语句及逐连接设置。演练库后缀仍由运行时添加。普通文件名中的问号按字面处理，若问号前存在同名非空旧文件，服务会拒绝打开并提示核实。不会自动合并或搬迁历史库。

- `webpanel/markets.go` 和 `market_meta.go` 只对公开行情及元数据快照按需生成普通和 gzip 两份响应。更新、过期切换都会换掉对应响应。会话、配置、监控状态继续按请求生成。走势图请求被取消后，其余等待者仍可按原有并发和频率限制重新取数。
- `monitor/rules.go` 只在同一轮复用上一次同一采样、窗口、容差的本地参考价查询。切换查找目标或需要回填时重新读取。`store/stock_chart.go` 先查每日有效报价边界，再查有数据范围内的半小时区间，另取一小时对照价。
- `frontend/02-status.js` 统一解释评估价格和涨跌幅。评估和记录列表按当前行内容、版本和展示时间更新。同一条规则仅报价或时间变化时，只更新对应字段，保留展开状态与键盘焦点。相邻两轮现货数据一致时，列表仍检查走势图时效。美股交易状态和报价新鲜度随时间重算。
- `monitor/webhook.go` 收到成功响应后，允许本地确认在重载取消时独立完成，最多 5 秒。进程中断、数据库写入失败或远端回执丢失仍可能导致重投。

## 配置和构建兼容性

配置仍由 YAML 标签定义字段，字段类型表只复用结构信息，重复键、别名、标量类型和多文档检查对每份输入独立执行。配置和季节优惠清单使用同一个 YAML 库。当前锁定 [pb33f/go-yaml v0.2.0](https://github.com/pb33f/go-yaml/tree/v0.2.0) 的 v3 兼容接口，解决事件队列在大配置保存时持续增长的问题。它是独立维护分支。后续如改回 [上游实现](https://github.com/yaml/go-yaml)，先复测队列内存、旧文件解析、规范输出、版本计算和规则 ID。

发布程序只打包安装器的文件白名单。解包使用候选目录旁的私有临时目录，边读取边计算摘要。只有清单、文件、大小和哈希都通过校验后，才建立候选目录并设置运行权限。跨平台构建只在系统与架构均匹配的 Linux 主机上执行产物。

## 常见扩展入口

「黑色星期五」随网页服务启动和停止。独立的 `internal/blackfriday` 每日访问固定的公开来源，不向第三方发送行情、配置或登录信息。厂商活动识别规则在 `vendors.go`，AI 清单在 `ai_feed.go`，生活 404 及 GitHub 开发工具清单在 `feeds.go`。后者使用 [CC0 年度数据](https://github.com/tushargugnani/awesome-black-friday-for-developers)，11 月至次年 1 月只展示有明确有效日期的记录。规则变更可用 `go test ./internal/blackfriday` 离线检查。

黑五的只读聚合结果由采集服务发布。网页与行情模块复用同一套按需编码逻辑，每次发布都重新生成响应缓存，即使采集时间字段未变。聚合结果最多复用到下一次采集、最近的优惠截止、来源失效、旧数据提醒变化或北京午夜。采集中可以读取陆续完成的来源。页面用同源响应时间校准截止时间，断网时仍会移除已到期优惠。

缓存文件在面板状态文件旁，后缀为 `.black-friday.json`，沿用已有原子写入与服务的可写目录。缓存分别记录检查时间和各来源成功时间。同日重启读取已有结果，跨日错过采集会补查。来源正常撤回的记录立即移除，失败时仅短期保留旧结果，仍按原截止时间下架。

| 要做的改动 | 从哪里开始 | 需要一起核对 |
| --- | --- | --- |
| 增加行情来源 | 在 `internal/provider` 实现 `Feed.Latest`、`Feed.Anchor`，由 `runtime.BuildFeeds` 选择。长连接可实现 `FeedRunner` | 来源标识保存在历史和冷却记录中。核对报价时间、跨来源隔离、缺历史及断线。若增加可选配置，在 `config` 同步声明 |
| 增加策略参数 | 在 `config/alerts.go` 定义校验与编译，在 `model.Rule` 和 `store/evaluate.go` 使用 | 对齐 `config/yaml.go`、`webpanel/alert_forms.go`、前端 `strategySchema` 和条件编辑器。覆盖模板、暂停、批量保存、重载和原有冷却键 |
| 增加自选和警报共用的展示字段 | 从 `monitor.Observation` 和 `setQuote` 开始，`Result` 已包含这些字段 | 核对 `/api/status` 的扁平 JSON 及 `frontend/02-status.js`，避免增加重复取价 |
| 增加通知渠道 | 先定义投递结果与时效，再接入 `recordEvent`、渠道任务及 `runtime/workers.go` | 分别测试入队失败回滚、演练、目标变更、进程重启、过期及诊断。命令行不会消费网页的 Telegram 队列 |
| 增加设置表单 | 在所属前端模块维护草稿，工作台只挂载模块，保存复用 `saveVerified` | 后端只修改所属字段，覆盖版本冲突、回读不符和其他草稿保留。新脚本需在 `scripts/build_frontend.py` 的 `SOURCES` 中声明 |

## 验证入口

从仓库根目录执行。网页测试使用现有 Node 测试依赖，浏览器环境见本地开发说明。

```sh
go test ./...
go test -race ./...
go vet ./...
python3 scripts/build_frontend.py --check
python3 -B -m unittest discover -s tests -p 'test_*.py'
npm --prefix tests/frontend test
npm --prefix tests/frontend run test:chromium
```

编辑路径的基准使用模拟配置和空的应用回调，计入表单解析、校验、序列化和版本计算，排除磁盘同步与网络。行情基准使用模拟传输和已经加载的交易对列表。

```sh
GOMAXPROCS=2 CGO_ENABLED=0 go test ./internal/webpanel -run '^$' -bench '^BenchmarkPanelEdit$' -count 5 -benchtime=350ms -benchmem
CGO_ENABLED=0 go test ./internal/provider -run '^$' -bench '^BenchmarkEquityCached$' -cpu 1 -count 5 -benchtime=200ms -benchmem
CGO_ENABLED=0 go test ./internal/runtime -run '^TestPollUsesOneFreshSpotQuotePerCycle$' -count 3
```
