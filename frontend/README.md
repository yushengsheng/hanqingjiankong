# Frontend SOURCE / 单 bundle 源码

**源码在本目录；`internal/webpanel/assets/app.js` 是已提交的生成产物，不可单独编辑。**
修改本目录片段后运行 `python3 scripts/build_frontend.py`（或 `make frontend`），同时提交源码与产物。CI/本地 `--check` 逐字节比较产物和固定清单输入，不会自动修复或写文件；直接改生成文件而未回源会失败。

## 构建与检查

```sh
# 项目根目录；只使用 Python 标准库，不安装 npm/bundler
python3 scripts/build_frontend.py
python3 scripts/build_frontend.py --check
python3 -m unittest discover -s tests -p test_build_frontend.py
node --check internal/webpanel/assets/app.js
# DOM 测试依赖仅用于开发，沿用已有 jsdom
NODE_PATH="$HOME/.cache/market-watch-qa/node_modules" node --test tests/frontend/*.test.cjs
```

脚本从自身位置定位项目，亦可从其他工作目录以绝对路径调用。固定有序清单是 `scripts/build_frontend.py:SOURCES`，**不 glob**；新增片段必须显式更新清单。构建使用 `read_bytes`/`write_bytes` 原样拼接，不添加分隔符、包装器、source map 或行尾规范化。源码 note 也来自第一个片段。

`make build`、`make test`、`make check` 会先核对生成产物（不会静默重建）；`make test` 同时跑标准库构建测试。`make frontend-test` / `npm --prefix tests/frontend test` 执行全部 DOM 用例。构建测试覆盖直接产物编辑、源码修改、缺失输入/产物、CRLF 原样保留、非清单文件与跨 cwd 调用。

## 固定顺序与职责

| 片段 | 职责 | 初次提取时原 app.js 行范围 |
| --- | --- | --- |
| `01-settings-core.js` | closure 开始、共享状态、输入规范化、基础配置、保存/读回与 Webhook 状态 | 1–691 |
| `02-status-rank-directories.js` | 北京时间/报价展示、状态/事件、专属榜单、现货/股票目录、极端配置、状态轮询 | 692–1727 |
| `03-diagnostics.js` | 只读诊断请求代际、队列与市场卡片、资格/新鲜度展示 | 1728–1872 |
| `04-configuration-workbench.js` | 配置挂载与事件、观察池、模板、逐标的警报、通知端点、页签与草稿 | 1873–3307 |
| `05-catalog-settings.js` | 币安股票目录凭据编辑、独立 revision、读回与失效边界 | 3308–3459 |
| `05-equation-events.js` | 方程式异动只读页签、频道/稳定游标分页、可见性/会话代际、来源与事件语义 | v0.9.1 新增 |
| `06-session-bootstrap.js` | API 请求、安全/会话、登录退出、页面生命周期与启动事件、closure 结束 | 3460–3648 |

这是**渐进职责分离，不是依赖隔离**：片段不是可独立加载/语法检查的运行时模块。第一个打开 IIFE，最后一个关闭；全部共享原来的词法作用域，保留声明和事件顺序，既有跨职责调用不改变。不要给片段各包一层 closure 或改成 ES modules。语法检查仅针对最终 `assets/app.js`。HTML/CSS、CSP、资源 URL、缓存/路由策略均不变，运行时仍只下载原来的单文件。

纯搬移先与相邻 v0.8.11 基线逐字节核对：235056 bytes / 3648 lines，SHA-256 `7c2a623f647c942a86d6c7d50685fc1370b70554c9f7a6ea716cf6d2f5279595`。证据为 release 目录的 `gates-iteration/frontend-split-byte-proof.json`。此后才增加 source note 与下面两处定向行为变更，因此最终产物不应再与旧基线字节相同；它必须与当前输入拼接完全相同。

## 方程式异动只读页签（v0.9.1）

`GET /api/equation-events` 仅读取独立事件库，页面不触发上游、配置写入或通知。全部与三个频道各自分页；最新页仅在当前页签且页面可见时每 5 秒读取。历史分页保留游标快照并暂停自动刷新，上一页使用同一浏览快照，回到首页显式刷新后重建后续分页边界。切换频道、页签、可见性及会话会中止请求并提升代际；旧成功或旧 401 均不得作用于新页面。错误保留上次读取并明确“非当前状态”。原文只走 `textContent`；来源链接只允许与事件编号一致的 `https://eqn.news/monitor/<no>`。缺结构字段保持未知；day 为较昨收，其余仅有已知 window 才标窗口。

合成验收：`NODE_PATH="$HOME/.cache/market-watch-qa/node_modules" npm --prefix tests/frontend run test:equation`。真实 Chromium 固定非北京时间时区，检查 320/768/1440px、200% 字体、稳定分页/过滤/错误恢复与隐藏页签不轮询；请求层拒绝外部请求、WebSocket 和任何 POST，不读取生产配置或通知存储。

## Panel status 合约

仅 `GET /api/status` 增加 `X-Market-Watch-View: panel`；URL、轮询、超时、AbortSignal、credentials、no-store 和 JSON 解码保持不变。服务端可据此只省去 `extreme_status` 顶层 legacy `gainers` / `losers`；其他调用不携带此 header。gzip 等响应压缩交给浏览器自动解码，不加应用层处理。

现货/合约采用 `spot_*` / `futures_*` 专属板，仍逐行检查 `market`。只要任一专属字段存在，缺失或空的另一方向/市场绝不回退 legacy。只有完全没有专属字段的旧合成 fixture 可在**现货**保留 legacy fallback；合约不使用混合板。股票板与诊断市场资格/代际逻辑不变。

定向验收见 `tests/frontend/panel-status.test.cjs` 与 `playwright-panel-status.cjs`：真实 fetch/header、删 legacy 前后两个市场榜单 markup 相同、缺边/空板不混用、旧现货兼容；Chrome 使用 loopback 合成 gzip 响应，不访问上游、不发生产 POST、不触碰通知 timer。
