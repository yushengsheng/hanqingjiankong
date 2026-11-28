# MW 前端修复验收

## 结果

- 完整 bundled-DOM 回归：**175 passed / 0 failed / 0 cancelled / 0 skipped**（原有 143 + 新增 32）。最终全量以 600s 超时运行，实际完成并退出 0；初次 180s 运行超时不作为最终结果。
- 真实 Chromium（`/usr/bin/google-chrome`）隔离 real-assets 验收：**12 passed / 0 failed**。
- 320 / 390 / 768 / 1280px，各 100% / 200% 文字；32 个页面布局样本（极端、自选含展开历史、模板、连接）：`scrollWidth === clientWidth`，榜单元素越界 0，非空 inline style 0。
- `node --check internal/webpanel/assets/app.js` 通过。HTML / JS / CSS 源码无 inline style。
- 所有 HTTP 为 fake fetch 或 Playwright `route.fulfill`；未知 URL fail closed，无生产登录、凭据读取或通知发送。仅修改隔离副本允许的 assets 与 tests/frontend；无 commit、无部署。

## 已覆盖修复

- MW01：GET settings 为唯一已保存极端配置来源，非默认 **20 / 25 / 50 / 80** 在首次进入、载入与整页刷新准确回填；状态请求失败不反转静音。极端 POST 显式提交 enabled=true、notify_wechat、四阈值与 revision，不包含 Webhook 目标。
- MW05：POST 响应非空字符串 revision + GET settings 严格核对 extreme（后端退役 webhook_id 必须为空）、普通保存配置、模板、逐标的警报、通知目标与 secret flags。未知/503/409/读回不一致禁止盲重试，保留草稿并提供载入入口；POST/GET 401 立即清私有 DOM；epoch 拒绝旧会话响应。
- 全局互斥：极端与普通、观察、模板、连接保存互斥，reload/logout/beforeunload 同步保护；极端保存等待中仍可编辑，已提交与后续草稿分离，普通运行/secret 草稿不重建不清除。
- MW14：通知徽章仅标记“已保存”状态，开关与阈值草稿明确未保存；全局放弃/离开保护包含极端草稿。极端页有独立载入入口；返回普通页恢复对应保存栏，只有极端草稿不显示普通保存栏。
- MW15：活动与已关闭模板编辑器纳入全局草稿保护；关闭、Escape、backdrop 后原始输入（含非法文本）可重开恢复；未确认编辑不冒充已确认列表。删除最后模板后下拉不复活旧模板。
- MW08/MW10：范围明确 USDT 现货 / USD-M USDT 合约、不含其他报价与 COIN-M，数量按交易对；去掉实时完整覆盖承诺。显示榜单更新时间、行情时间、连接/最近接收/过期数量；新字段缺失有明确 fallback，状态失败/过期在极端页警告；scanner 状态缺失不保留健康假象。
- MW16：合约事件归数字货币，native history 默认折叠；说明仅最近 50 条及样本计数。单列 Webhook accepted/pending/failed/cancelled/expired/not_queued/未知，HTTP accepted 不代表电话接通，缺字段不猜微信送达。extreme-* 的 not_queued 明确为仅微信的预期路由；24h 极端事件标为“交易所滚动24小时统计”，普通规则保持滚动窗口；参考时间只取事件 anchor_time。
- MW17：长币名、长价格、超长涨跌幅可换行且不截掉信息；通知开关分行、按钮不拆单字，触控目标 >=44px；保持 Apple 简洁风格和 0 inline style。

## 测试与证据

运行：

```sh
NODE_PATH=/home/wengyanling----/.cache/market-watch-qa/node_modules \
  node --test tests/frontend/ui.test.cjs tests/frontend/mw-regression.test.cjs
NODE_PATH=/home/wengyanling----/.cache/market-watch-qa/node_modules \
  node --test tests/frontend/playwright-mw.cjs
```

`npm test` 已包含两套 DOM 测试；`npm run test:chromium` 运行真实浏览器验收（需环境提供 playwright-core 和 Chrome）。

证据目录：`tests/frontend/evidence-mw/`

- `dom.tap`：最终完整 DOM 输出，175/175。
- `chromium.tap`：最终 Chromium 输出，12/12。
- `chromium.json`：每个浏览器 case、布局几何和提交 payload。
- `summary.json`：程序聚合的最终计数、32 个布局样本与 assets SHA-256。
- `extreme-{320,390,768,1280}-{1,2}.png`：真实 assets 长数据完整页面截图，2=200%文字。
- `focused.tap`：中间增量回归记录，不作为最终总数依据。

## 边界 / remaining

- 前端范围内无未通过项目；最终测试无控制台异常、无逃逸请求。
- 未接触生产，没有部署、提交、登录或发送通知；运行时/scanner/数据库/Python 与真实 feed 连通性由父/其他 worker 验收，不能从本隔离 UI 测试推断。
- 工作副本未含 `.git`，所以不能在其中提供 git diff；文件内容与最终 SHA-256 已在证据中保存。
