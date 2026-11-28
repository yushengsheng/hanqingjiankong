# 观察工作台 DOM 集成测试

真实 assets 回归覆盖原有安全/数据保留与工作台控件、表格、榜单目录、北京时间、诊断代际及 panel 状态传输用例。包括快捷增删/Enter/批量原子性、页签市场草稿保留、真实数据映射/排序/筛选/断网、Go 规范化窗口友好显示而不改原值，以及两位百分比保留微小变化方向。浏览器验收见 `QA-WORKBENCH-V3.md`，本次源码/传输定向证据见 release 的 `gates-iteration/`。

实际加载 `../../internal/webpanel/assets/index.html`、`app.js` 与 `app.css`，使用 Node 内置 test runner + jsdom。资产路径相对于本测试文件，不依赖当前工作目录或个人目录。

仅 DOM 测试需要 jsdom；生产前端无包依赖或第三方资源。源码见 `../../frontend/README.md`，标准库构建器按固定顺序原样拼接，仍只部署一个 `app.js`。不要直接修改生成产物；先改 `frontend/`，运行 `python3 scripts/build_frontend.py`。npm 的 check/test 与 Makefile build/test 均校验源码和产物一致。

```sh
# 项目根目录执行；依赖仅装在 tests/frontend/node_modules
npm install --prefix tests/frontend --ignore-scripts
npm --prefix tests/frontend run check
npm --prefix tests/frontend test
```

已有单独 jsdom 安装时也可以不安装项目依赖：

```sh
NODE_PATH=/absolute/path/to/existing/node_modules node --test tests/frontend/ui.test.cjs
node --check internal/webpanel/assets/app.js
```

## Panel status 定向回归

`panel-status.test.cjs` 使用 jsdom 断言真实 fetch options：只有 `GET /api/status` 携带 `X-Market-Watch-View: panel`，URL、读策略不变；去掉 legacy 两板后专属现货/合约 markup 保持相同。缺失/空专属板不能混入 legacy，完全旧式 fixture 只保留现货兼容。

`playwright-panel-status.cjs` 启动仅 loopback 的合成 HTTP 服务，对实际 Chrome 请求记录 header 并发送 gzip JSON，检查浏览器自动解压与两个市场切换。所有页面请求限于该服务且只允许 GET；不使用生产凭据、API 或通知发送。可在项目根目录执行：

```sh
NODE_PATH="$HOME/.cache/market-watch-qa/node_modules" node --test tests/frontend/panel-status.test.cjs
# 发布证据请先复制测试和资产，保留 tests/frontend 与 internal/webpanel/assets 相对布局。
# 将 MW_PANEL_EVIDENCE 指向隔离证据目录；默认 Chrome 为 /usr/bin/google-chrome。
NODE_PATH="$HOME/.cache/market-watch-qa/node_modules" node --test tests/frontend/playwright-panel-status.cjs
```

所有 fetch 都使用合成的 API fixture，不访问生产服务器、不校验真实行情、不发送 Webhook 或电话。测试执行实际 DOM 事件与实际页面 JS，不是源码字符串匹配。CSSOM 只检查样式接入，不能替代真实手机浏览器布局验收。

覆盖：独立 `markets.binance/alpaca` 数组与保存载荷；增标的不复制策略表单；空关注池与空池模板；不注入股票预设；逗号/中文逗号/空白拆分、不自动改代码；重复/小写/数量/展开上限；窗口、阈值、高级字段；市场内 ID 唯一、移除确认、label 关联；只写凭据、CSRF、登录/退出读回、401/400/403/409；live/删除确认；保存中禁用与成功 GET 核对、内容不符/规范化/断网不确定状态；状态刷新保留两个市场的草稿、凭据、焦点和折叠状态；安全渲染真实 snake_case 结果与可读的标的/窗口标题。

TDD 记录：先观察旧 UI 缺少关注列表测试失败，再实现首条路径；随后独立观察 grouped save、空池非空策略要求、代码校验、结果标题、限制、读回不符和格式不完整各行为的失败，再补实现。原有 13 项行为保留并改为 markets schema（重复 ID / 小写标的用新 watchlist 用例替代）。
