# Frontend SOURCE / 单 bundle 源码

**源码在本目录；`internal/webpanel/assets/app.js` 是已提交的生成产物，不可单独编辑。**
修改本目录片段后运行 `python3 scripts/build_frontend.py`（或 `make frontend`），同时提交源码与产物。CI/本地 `--check` 逐字节比较产物和固定清单输入，不会自动修复或写文件；直接改生成文件而未回源会失败。

构建器也为主页面的 `index.html`、`app.css`、`app.js` 生成同名 `.gz` 文件。修改其中任何输入后都需运行 `make frontend`，一并提交生成物。Go 只内嵌压缩版，普通响应按需解压。检查时比较解压后的完整字节，兼容不同 zlib 版本。首次设置页面独立内嵌。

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

| 片段 | 职责 |
| --- | --- |
| `01-settings-core.js` | 共享状态、运行设置表单、草稿检测与重新载入 |
| `01-inputs.js` | 标的与数值输入、时长转换和编辑 |
| `01-strategies.js` | 条件字段、策略校验、模板匹配和警报分组 |
| `01-settings-write.js` | 服务器配置解析、保存、版本与内容核对 |
| `02-status.js` | 观察结果、行情与时间展示、触发历史、状态轮询 |
| `03-diagnostics.js` | 通知队列只读诊断与请求状态 |
| `04-configuration-workbench.js` | 组装页面、挂载各模块、切换页签与市场、按当前浏览器标签页恢复导航 |
| `04-external-links.js` | 菜单外部链接、名称与网址编辑、独立保存 |
| `04-watchlist.js` | 自选与已设警报的筛选、实际监控报价、警报窗口、状态和自选保存 |
| `04-conditions.js` | 警报和模板共用的条件编辑器 |
| `04-templates.js` | 模板列表、弹窗、独立草稿与保存 |
| `04-webhooks.js` | 通知渠道编辑、保存、手动测试和引用计数 |
| `04-alert-drawers.js` | 单标的警报抽屉、快捷条件、套用模板和内联通知渠道 |
| `04-telegram.js` | Telegram 全局同步、只写凭据、手动测试与清除 |
| `05-equity-board.js` | 美股名称与标识、股票和永续的涨跌周期、历史参考价、报价状态与详情 |
| `05-market-board.js` | 各市场共用的表格、图标、分页、历史请求队列和走势绘制，以及币安现货市场快照 |
| `05-alert-center.js` | 逐条暂停、复制、批量套用模板与删除 |
| `05-black-friday.js` | 黑色星期五的每日优惠、数据来源、分类、厂商筛选、搜索和优惠码复制 |
| `06-session-bootstrap.js` | API 请求、安全、会话及页面生命周期 |

首个片段打开 IIFE，最后一个关闭。各片段共享词法作用域，按清单拼接成单个脚本后做语法检查。

## 新增或调整功能

- 新增表单时，把事件绑定和渲染放到所属模块。工作台只负责调用挂载函数。新增 JS 片段后同步更新 `SOURCES`，构建测试会检查清单遗漏与重复。
- 新增警报字段时，先更新 `strategySchema`、条件输入和 `validConditions`。模板和警报共用输入、回读和比较规则。套用模板时，标的警报的编号和暂停状态单独处理。
- 修改配置时，通过 `saveVerified` 传入提交内容 `payload` 和预期公开变更 `changes`。保存期间由 `state.pending` 标记当前操作。服务器接受后由 `onAccepted` 清除只写凭据。版本与公开字段核对通过后，更新 `state.baseline` 并执行 `saved`，仅清理该操作已保存的草稿。手动测试通知独立调用各自的测试接口。
