# 方程式异动 UI / API 定向验收（合成数据）

范围：v0.9.1 source 工作树的 `internal/webpanel/**`、`frontend/**`、固定前端构建与测试。未部署、未提交、未接触 live；未发送真实通知。

## 行为 RED → GREEN

- 首先新增 `TestEquationEventsUnavailableReadOnly`，真实运行返回 404 而预期 503（RED）；实现路由后通过。
- 首先新增 DOM lazy tab 行为，真实运行失败 `missing independent 方程式异动 tab`（RED）；实现后通过。

## 已执行与结果

Go 均使用：`PATH=$HOME/.local/share/market-watch/go1.27.2/go/bin:$PATH GOPATH=$HOME/.local/share/market-watch/gopath GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=1 GOENV=off GOWORK=off`。
Node 均使用：`NODE_PATH=$HOME/.cache/market-watch-qa/node_modules`。

- `go test -p=1 ./internal/webpanel -count=1`：PASS，最终运行 25.871s。
- `go test -race -p=1 ./internal/webpanel -run '^TestEquationEvents' -count=1`：PASS，3.578s。
- `python3 scripts/build_frontend.py`：已从 7 个固定片段重建 app.js。
- `python3 scripts/build_frontend.py --check`：PASS，254587 bytes。
- `python3 -m unittest discover -s tests -p test_build_frontend.py`：6/6 PASS。
- `node --check internal/webpanel/assets/app.js`：PASS。
- `node --test tests/frontend/equation-events.test.cjs`：最终 10/10 PASS。
- `node --test tests/frontend/equation-events.test.cjs tests/frontend/panel-status.test.cjs tests/frontend/spot-extreme-directory.test.cjs tests/frontend/beijing-time-stock-rank.test.cjs`：53/53 PASS（时间分组微调前；最后改动仅 equation 自有片段，已单独重跑上述10项与Chromium）。
- `node --test tests/frontend/ui.test.cjs`：154/154 PASS，319.823s（最后 equation 自有语义/时间分组微调前；普通tab/设置代码未再变）。
- `git diff --check`：PASS。

曾尝试串行全部 DOM，300s 外部预算耗尽，不能称全量 PASS；随后单独给 ui.test.cjs 420s 预算，154/154 完整通过。其他已完成组未无谓重跑。

## 真实 Chromium

`MW_EQUATION_EVIDENCE=$HOME/.hermes/cache/scratch/equation-chromium-v091 node --test tests/frontend/playwright-equation-events.cjs`

最终 3/3 PASS（23.425s），执行 `/usr/bin/google-chrome`，时区 `America/Los_Angeles`。320/768/1440px 均实测 `scrollWidth == clientWidth`，普通及200%字体内容全部落在页面内，按钮/来源链接高度均 >=44px，时间字号普通12.8px/放大32px。覆盖字面原文/XSS、合约/现货/未知、day较昨收、纳秒原始datetime/北京时间、退避补漏、游标分页/上一页缓存、过滤空页、读取失败保留并降级/重试恢复、设置草稿保留、普通tab完整5.5s不发方程式请求。DOM另覆盖过滤/会话/可见性旧响应与旧401隔离。

请求层只允许当前 fixture origin 的明确 GET 路径；拒绝所有外部请求、WebSocket、任何POST。fixture数值与时间均为合成测试数据，不是在线采集证据。来源链接未点击，不调用上游或通知。

最终 Chromium 消费的资源 SHA-256：
- index.html `cc624a50a4b01a8b96ca61ae84fec352c11e978bd39d5766c9e9f964bc049b00`
- app.js `808c8e8b3f3129fde1148644f19d5533316c6b518f89df1fe43380cf133b45d1`
- app.css `4f266ee49b9c1e837a6f6798430b27bf05224ec387af1a63c3664821c42813f2`

截图、geometry JSON 与资源摘要位于上述 evidence 目录（scratch可能自动清理；发布所有者可封存）。

## 边界

API只调用 `Options.EquationEvents`，严格拒绝未知/重复/空/越界参数，2s context，继承已有鉴权/同源/no-store；callback错误只回固定中文，不暴露文件路径或上游。后端采集、实际Snapshot与app接线由另一工作者负责，本组不证明真实采集可用或生产可靠性。历史页明确标分页快照、暂停自动刷新，不冒充当前采集状态。未增加通知、配置表单或写入入口。
