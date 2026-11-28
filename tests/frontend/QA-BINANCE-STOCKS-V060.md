# v0.6.0 币安真实股票行情验收

## 已实际验证

- 全仓 `go test ./... -count=1`、`go vet ./...`、`CGO_ENABLED=1 go test -race ./... -count=1`、`go mod verify`、`git diff --check` 通过。生产 `CGO_ENABLED=0` 静态构建、`--version` 返回v0.6.0，`--check` 无网络/通知副作用。
- 前端DOM **120/120** 全部通过：保留原111个用例，增加真实股票source、USD中间价/BBO/真实时间/未知状态、历史预热不造百分比、休市/停牌/断线/过期、无凭据保存、标的别名和4条独立保存链路source读回保护。
- 实际只读公开WS：`MARKETWATCH_LIVE_STOCKS=1 go test ./internal/provider -run '^TestBinanceStocksLiveReadOnly$' -count=1 -v` 通过。QQQ/AAPL都收到源时间新鲜的真实股票BBO，中间价由买卖价计算，feed为`binance-stock-midpoint`。本次不涉及任何交易或账户请求。
- 真实候选服务同时观察BTCUSDT、QQQ、AAPL，GETstatus为股票BBO/真实报价时间及1h `warming_up`，没有伪造股票历史或使用永续回补。无警报的AAPL也积累SQLite股票历史；候选重启后查询累计396个同feed真实样本（此数是当时快照，非生产历史），窗口仍不足即保留预热。
- 本地WS+SQLite+HTTP接收器端到端测试 `TestStockPersistentWindowsAndLocalNotification`：隔离fixture历史分别提供1h/1d/7d锚点，重开SQLite后3个窗口都独立触发，只发到指定本地目标；再次Deliver不重复，最终3个本地请求。fixture历史不写入生产，不能称生产已积累7天。
- 针对空/null/未来/旧/倒序/交叉或非有限BBO、同T新E、阶段增量/旧阶段、停牌恢复、断线重连缓存作废、握手挂起取消、Ping及消息上限均有本地回归。没有网络时不fallback至永续/Yahoo，报错不输出远端body/凭据。
- Chromium真实DOM：币安美股（股票）显示USD买卖报价中间价、买价/卖价、源T、隔夜/未知状态；QQQ1h明确「积累股票历史（需1小时）」，未配置AAPL仅观察；连接页完整隐藏Alpaca凭据。
- 实际弹层不改变URL；输入全角９８％保存后真实API读回98、目标local，显示保存成功，QQQ已配置绿色/AAPL未配置红色；source、演练、关注及目标其余设置保持。仅隔离候选写入，无生产编辑/人工测试。
- Chromium390px页面scrollWidth=390，无全页横溢出；弹层保存按钮可达。
- 发布脚本预检读回用户当前dry_run=false，不改回演练；3个关注、1个逐标的策略均保留。source-only迁移回归保持公开配置/秘密/模式，独立离线outbox保护用例仅取消旧股票feed pending，不影响加密/新股票或已处理任务。

## 价格/历史限制

股票公开流主指标是BBO中间价，不是最近成交。price流实测稀疏且某些价格时间较旧，绝不用于替换中间价或历史；其mp仅作有时间顺序的市场阶段。calendar/tradingStatus只在变化时推送，没收到时显示未知，不虚构交易状态。收到明确休市/停牌时暂停评估；断线立即作废旧报价资格、重新连接后必须新BBO。

未验收免凭据同口径历史回补。股票条件需从接入后持续采集相应滚动窗口，1h/1d/7d不保证上线即评估；缺口或休市导致目标时点无容差内样本仍预热。历史未作拆股/分红复权，本实现不是企业行动调整后的投资收益率。没有覆盖整场交易/假期的长时间无人值守实测，也未验证任何真实电话送达。

独立初审发现恢复状态允许值与中间价浮点公式不一致，已统一至provider的TRADING_RESUMED/SHORT_SALE_RESTRICTED与bid+(ask-bid)/2；全仓回归/race通过，最终独立复审及线上报告另见VERIFICATION.md与data/binance-stocks-v060-deployment-report.json。
