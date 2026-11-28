# v0.5.1 币安股票/ETF永续验收

## 实际实现

显式equity_source=binance_futures时，股票观察与警报都来自币安USDT股票/ETF永续实际成交，历史来自已收盘分钟K线；legacy内部market=alpaca仅为保留已有数据键，不代表实际来源。Feed=binance-equity-perp-last，与现货/Alpaca分开存储和布防。不需要Alpaca key，页面隐藏整块凭据并明确USDT、永续合约非现货。逐标的警报、多命名Webhook及安全确认均保留。

## 父代理执行

- 全Go test/vet/race通过，模块校验、JS语法、diff检查、静态v0.5.1构建通过。
- 全量实际assets DOM **111/111 PASS**，保留原106并加5个来源/别名/密钥隐藏/保存来源一致性测试。
- 独立限定审查passed：metadata市场过滤、真实时间/闭合锚点、来源隔离、无凭据、限时限流、错误安全和source-only迁移均未发现阻塞。
- 真实公开exchangeInfo为1,151,287字节、927条symbol，超过通用行情1MiB限制；metadata单独有限4MiB，其他quote/bar保持1MiB。按metadata只接受TRADING/TRADIFI_PERPETUAL/EQUITY/USDT/TradFi，拒绝同名币/商品/预上市，不猜未知股票。
- 实际adapter只读opt-in验证QQQ/QQQUSDT/AAPL/AAPLUSDT：真实p/T、1h历史已收盘锚点，Feed一致，实际时间新鲜，不调mark/index、不发送Webhook。
- 全race负载发现fixture对所有case使用30ms导致malformed前置metadata先超时；改为非timeout2s、timeoutcase预热前置metadata后200ms单独限制，原no redirect/安全报错/一次请求等断言保留；全仓race重跑通过。
- source-only离线迁移测试保留现有modern Alerts/Endpoints/Markets/secrets及dry_run=false，不把用户已启用的正式模式改回演练。

## Chromium与真实隔离候选API

回环18565/bridge18564，独立账号/数据库，dry_run=true、不用生产凭据。初始BTCUSDT/QQQ/AAPL，QQQ1h99%条件。

- 无Alpaca凭据，QQQ和AAPL观察均watching、实际USDT价格，QQQ1h实际评估observed，QuoteTime及AnchorTime真实；events=0/outbox=0。
- UI显示「币安美股永续」和来源声明，表格价格带USDT、Feed实际成交；连接设置Alpaca两个输入完全不可见，说明无需API密钥。
- 输入全角ｑｑｑ／ｕｓｄｔ判重不新增；AAPL弹层设置99%并选本地目标保存成功转绿；GET读回无Alpaca需求，runtime随后AAPL也observed。
- 390px整页宽390、弹层374，无横向溢出。无网页跳转或secret回显。

## 发布

2026-10-21备份 `/home/wengyanling----/market-watch-backups/binance-equity-v051-20261021-093435` 后上线；仅源配置+新程序。关注列表、1个已存逐标的警报、1个Webhook及秘密完全保留；用户当前dry_run=false也原样保留。生产没有新增测试标的，没有人工测试/拨号；原已启用自动通知按用户配置继续运行。

第一次部署因验证脚本把预期revision仍当旧值而自动回滚成功，未丢配置；修正为源变更应产生新revision，再核对其余所有公开字段完全一致，第二次部署成功。报告data/binance-equity-v051-deployment-report.json，线上资源字节/运行程序匹配、active/running/NRestarts0。

范围：币安股票永续价格可与美股现货偏离，只覆盖实际上线合约，非全美股/无SLA承诺。原未配置股票关注列表保持空，不擅自帮用户加QQQ。
