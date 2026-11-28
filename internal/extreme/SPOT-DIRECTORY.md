# 币安全量现货目录

`GET /api/spot-extreme-symbols` 需要面板会话，只读，不因访问或翻页触发上游请求。`q` 是最多 128 字节的合法 UTF-8 字符串，按去除首尾空白后的大小写无关交易代码子串匹配；`ETH/BTC` 不会改写为 `ETHBTC`。默认 `offset=0&limit=50`，允许 `offset=0..100000`、`limit=1..200`。以交易代码升序分页，`total` 是当前筛选结果的完整行数，空页返回 `items: []`。

- 行：`symbol`、`base_asset`、`quote_asset` 保留 Binance 原样 UTF-8 字符；`state` 为 `fresh`、`historical` 或 `unavailable`。仅有有效行情时提供正数 `price`（以 `quote_asset` 计价）和 UTC RFC3339 `quote_time`。
- 目录：`catalog_at` 是最后一次成功读取时间，`catalog_generation` 是本进程内成功次数，`catalog_error` 是最近刷新失败的简洁说明。第一次成功前二者为空/省略。刷新失败保留上一次成功目录，成功后清除错误；内存记录不跨进程重启。
- 元数据：固定无鉴权地址 `https://data-api.binance.vision/api/v3/exchangeInfo?permissions=SPOT&showPermissionSets=false`，只纳入 `TRADING` 且 `isSpotTradingAllowed=true` 的交易对，不限制计价币种。`symbols` 及每行身份/状态字段必须使用准确拼写、类型且只出现一次；拒绝重复交易代码、未知状态和无效 JSON，校验并跳过不参与目录的字段，不展开保存其嵌套内容。仅面板运行接入，极端监控停用启动时不发请求，启用后独立读取，间隔至少一小时；429/418 的较长 `Retry-After` 会延后重试。请求超时 12 秒、响应最多 16 MiB、最多 10,000 条元数据，不跟随重定向。[1][2]
- 行情：复用原 Spot `wss://stream.binance.com:9443/ws/!ticker_1d@arr` 帧 `c`（最新价）和 `C`（行情统计收盘时间，不是最后一笔成交的时间）；流只推送有变化的交易对，所以全量上市目录不等于全量实时行情。当前连接收到、且源时间不超过 120 秒的报价为 `fresh`；其他已知报价为 `historical`，无有效行情为 `unavailable`。不会新增逐标的 REST 报价、订阅或另一路行情源。[3][4]
- 身份切换：同一交易代码的基础币或计价币变更时，清掉旧报价；退市或停牌移出目录时同样清除。首次加载之后，每个新进入目录的交易代码都视为可能重新上市，即使已缺席很久，也无需保存历史退市代码。变更或重新纳入后，只有 `E`（事件时间）和 `C` 均严格晚于本地成功切换时间加 5 秒（允许的时钟偏差）的帧可恢复报价；同毫秒及边界均拒绝，未变更的刷新不移动此边界。该机制仅覆盖本进程中通过成功刷新观测到的身份切换。

目录展示不改变已有 USDT 榜单、观察计数、采样、告警及冷却口径。

## 预检证据（不访问项目生产服务）

- 2026-11-23 09:30:50 UTC，固定公开 URL 无 Key 返回 HTTP 200；7,019,658 字节、3,711 条元数据，筛出 1,376 个活跃现货交易对、26 种计价资产。09:48:13 UTC，实际 Go 目录解析器直连仍确认相同活跃数和计价资产数，含 6 个原样 UTF-8 交易代码。
- 2026-11-23 09:30:39 UTC，原 `:9443` 公开流有 7 个有效帧、176 个不同有效行情标的，其中 57 个不是 USDT 计价，样本实际含 `BNBUSDC`、`BTCJPY`；短采样没有观测到 Unicode 行情，不意味不支持或全量有实时价格。

## Sources

[1] https://developers.binance.com/en/docs/products/spot/faqs/market_data_only
[2] https://developers.binance.com/en/docs/catalog/core-trading-spot-trading/api/rest-api/general
[3] https://developers.binance.com/en/docs/catalog/core-trading-spot-trading/api/ws-streams/~
[4] https://developers.binance.com/en/docs/products/spot/web-socket-streams
