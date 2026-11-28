# UI7 运行诊断映射定向验证

范围：仅 `internal/webpanel/assets/app.js` 的诊断渲染与对应 frontend fixtures/tests；沿用已有 UI4–6，不更改通知发送/生产设置，不 commit。读取 release 相邻的 `diagnostics-contract.json` / `notify-contract.json` 后实现。

## 已实现

- Telegram 保留状态计数与含归档的 unresolved_counts 分开；发送中单列在途/中断不确定，不自动重放。最老等待年龄、旧记录年龄未知数量、cursor/source_max_rowid/unconsumed_rows、目标退避及历史截止、DB/WAL 字节数。
- last_poll 显式是轮询开始，不是成功或送达；缺失/未来时间未知，超过 90 秒独立提示活性检查；零未解决记录不证明活性或送达。
- Webhooks pending/accepted/failed/expired/cancelled、needs_attention、DB/WAL 字节数；available:false 时拒绝使用附带零值。
- `/api/status` 的美股/现货/合约诊断读取真实当前状态资格；hide/show 旧请求、状态失败、未核实代际或状态超过 10 秒未更新时标明上次读取/未知。连接/接收时间与榜单样本源时间分列；接收时间不冒充源时间。
- 逐窗买一/原价格/现货/合约统计仅计返回榜单里的合格源时间样本，明确不是全市场窗口覆盖；字段缺失/断开为未知，不以空默认值伪造健康零。美股 20 秒、crypto 120 秒，排除未来源时间。
- diagnostics 显示服务端 checked_at，不用当前浏览器时钟冒充缓存数据检查时间；旧 schema、缺失/无效数字与时间、不含任意错误正文，安全 textContent/DOM 构造。
- 保留懒加载 GET、collapse/visibility/session fence、401 清 DOM，诊断刷新不提交独立草稿。未做实际发送测试，不保证设备送达。

## TDD

1. `diagnostics maps retained ...` 首次 RED：`telegram.pending` 为 undefined 而非 `2`。实现队列映射后该用例 GREEN。
2. `diagnostics market source ...` 首次 RED：缺少 `stock.current`。实现受代际与时间资格限制的行情诊断后 GREEN。
3. legacy/zero/held-status/status-failure 用例为新增边界覆盖，非额外声称 RED 周期。

## 实际定向结果

依赖：`NODE_PATH=/home/wengyanling----/.cache/market-watch-qa/node_modules`。

- `node --test --test-name-pattern='^(runtime diagnostics|diagnostics)' tests/frontend/beijing-time-stock-rank.test.cjs`：**9 passed，0 failed**（本轮新增 6 项，复用/增强既有 3 项）。覆盖真实值映射、status 旧代际响应、过期/失败恢复、旧 schema/不可用、缺失活性、晚响应隔离与 401 清理。
- `node --test --test-name-pattern='diagnostics' tests/frontend/playwright-stock-extreme.cjs`：**3 passed，0 failed**（本轮新增 2 项 populated geometry，复用既有 1 项只读/草稿测试）。320px、100% 和 200% 文字：两项均为 `{viewport:320,scrollWidth:320,cardCount:5,valuesFit:true}`；浏览器 America/Los_Angeles 下显示北京时间；无 inline style/onclick，无 POST。
- `node --check internal/webpanel/assets/app.js` 与 `git diff --check -- internal/webpanel/assets tests/frontend`：通过。

全部诊断 fixture 为合成 GET；没有读取生产 DB/密钥，没有生产 POST/通知/电话。没有重复已通过的主 DOM 214、定向 41、Chrome 10 全套；上述旧证据不与本轮数量简单相加。父代理独立审查后执行正式门禁。
