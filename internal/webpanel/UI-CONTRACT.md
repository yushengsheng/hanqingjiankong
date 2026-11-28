# 观察工作台 UI 契约：v0.5 逐标的警报与命名通知

以 `ALERTS-V5.md` 为最终产品/API契约；覆盖旧统一警报设计。前端仅同源 `assets/app.js` / `index.html` / `app.css`，无生产 Node 依赖。动态文字全部 textContent，不读写 Cookie/localStorage/sessionStorage，秘密仅输入内存，401/退出移除全部私人 DOM。

## 用户交互

- 现代 GETsettings 同时含 `alerts:[]` 和 `webhooks:[]`，实际导航仅「自选观察 / 连接设置」，旧统一策略 tab 隐藏，不给新标的继承全局条件。缺少两字段的旧测试/兼容响应仍可展示旧表单；只缺其一、null、结构损坏不得降级并覆盖当前配置。
- 观察页每行「警报 · 已配置 / 警报 · 未配置」「移除」。已配置绿色、未配置红色且含文字；只代表存在保存配置，不代表启用正式通知或电话可用。
- 添加观察按钮/Enter 即时 POST watchlist，再 GET settings 核对；无策略/Alpaca/Webhook要求。移除同样即时，无普通移除确认，同时核对只删除此标的 alerts，其余标的警报保持。重复规范代码不重发。最大100标的/市场，输入兼容、全角、交易对分隔规则保留。
- 只有核对成功后才变更已保存表格/版本。请求中锁定其他写操作，重复点击不重发。400/403保留输入；409/网络/5xx/成功但读回不符锁定重复提交，明确要求重载。401清空私人DOM。只更新 baseline/revision 和目标列表，不重建其他编辑器、不清理无关凭据草稿。
- 折叠高级批量追加/完整列表仍为清楚标注的待保存草稿；同市场完整列表草稿与即时操作不能安全合并时明确阻止。其他市场列表、运行、凭据、警报和通知目标草稿均不阻止普通观察。
- watch_quotes 按 market+symbol 优先提供最新价格、报价本地时间；yahoo-public 明示「公开参考 · 可能延迟/休市 · 不用于警报」，同时保留 unavailable/stale 等实际异常，不造0价。不从报价制造窗口涨跌；窗口列只来自对应标的已保存条件及真实 last_results。无警报显示「仅观察 · 未配置警报」。离线明确「离线 · 上次」。
- 点击警报打开站内 role=dialog / aria-modal，不导航、不改URL。标题市场+symbol，可增删最多10条件，窗口/阈值/方向/冷却友好控件，reset/容差/有效期/ID高级折叠。每条件必须选择已保存、有地址的命名通知目标；无目标提示到连接设置。条件使用原输入兼容及精确纳秒读回比较。
- 关闭/ESC不保存，保留该标的会话内草稿，返回原行警报按钮焦点。焦点限制在模态内，背景主编辑区 inert。取消不改变已保存配置。保存独立 POST + GET，成功明确「保存成功」，核对后按钮才变绿。空条件删除本标的全部警报。正式模式有条件保存需确认可能电话；无Alpaca美股可保存但明确警报未启用、公开参考不能报警。
- 连接页管理最多20命名目标：自定义名称、新增 UUID、URL password只写、headers高级JSON、留空保留当前同ID秘密。新目标必须HTTPS地址；已有未配置default可仅改名，{}明确清空header映射（headers_configured为后端保存JSON存在标志）。名称trim，URL/key/header值不转大小写、不trim、不规范化。被已保存警报引用不能删除；其他删除确认，保存完整列表才生效。
- 通知目标独立保存并核对完整安全列表及其他配置未变；接受写入即清除提交的URL/header输入，读回失败不冒充成功。普通观察/运行/警报保存不清无关通知目标秘密草稿；保存目标不清其他草稿。
- 保存条仅运行/高级列表等草稿或冲突需要时出现；重载、退出、离页保护同时覆盖会话内模态/目标草稿。运行设置保存仅POST旧完整markets空strategies+运行/Alpaca字段，不POST alerts/webhooks，不覆盖其独立草稿。运行保存成功在顶部提示。

## API / 安全

所有请求 same-origin / no-store；POST Content-Type JSON + X-CSRF-Token，15秒超时。schema:

- `POST /api/watchlist {revision,market,symbols}` -> `{revision,message}`。
- `POST /api/symbol-alerts {revision,market,symbol,strategies:[{id,window,direction,threshold_percent,cooldown,reset_ratio,anchor_tolerance,max_price_age,webhook_id}]}`。
- `POST /api/webhooks {revision,webhooks:[{id,name,url?,headers?}]}`。
- GET `/api/settings`原安全字段 + `alerts:[{market,symbol,strategies}]` + `webhooks:[{id,name,configured,headers_configured}]`。白名单读取，误返回秘密字段不进入DOM。
- GET `/api/status` watch_quotes 与 last_results 完全独立；旧响应无watch_quotes仍兼容。
- GET `/api/webhook/status?webhook_id=ID`，POST `/api/webhook/test {revision,confirm:true,request_id,webhook_id}`。每目标明确真实请求/演练仍可能电话费用confirm，UUID仅确认后生成。预先读取当前状态并在await后核对epoch/revision/dirty，再发一次。结果必须GET核对target/request/event/revision；未知/缺失/错目标不重发、不声称拨通；只展示固定安全文字和有效HTTP数值，不显示后端message/远端body/URL。冷却显示上次读取值，手动刷新；sending/unknown/dirty/冲突/读取中禁用。旧revision请求不能越过新保存状态或新登录。

## 验收选择器

- 观察：`#<market>-add-symbol` / `#<market>-add-button` / `#<market>-symbol-message`，`#watch-table tbody tr[data-symbol]`，`[data-alert-symbol]` / `[data-remove-symbol]`，`.alert-action.configured|unconfigured`，`[data-column=price|change]`，`.quote-time` / `.row-status`。
- 模态：`#alert-dialog` / `#alert-dialog-title` / `#alert-conditions .strategy-card`；字段沿用 `[data-field=id|window|direction|threshold_percent|cooldown|reset_ratio|anchor_tolerance|max_price_age|webhook_id]`；`#add-alert-condition` / `#save-symbol-alerts` / `#close-alert-dialog` / `#alert-message` / `#alert-target-guidance`。
- 目标：`#named-webhooks` / `#endpoint-list .endpoint-card[data-endpoint-id]` / `[data-endpoint-field=name|url|headers]` / `[data-endpoint-saved]` / `[data-test-endpoint]` / `[data-refresh-endpoint]` / `[data-remove-endpoint]` / `[data-endpoint-result]`；`#add-endpoint` / `#save-endpoints` / `#endpoints-message`。
- 原运行、Alpaca、登录、保存、状态、时长数字单位/快捷窗口选择器保留；现代schema统一策略导航hidden，仅旧fixture兼容。

## v0.5.1 币安股票/ETF永续来源

- `GET /api/settings` 的 `equity_source` 只接受 `alpaca|binance_futures`，旧响应缺失时仅兼容为 `alpaca`；显式未知值拒绝加载。内部 market=`alpaca` 不改名、不当作真实数据源。浏览器不提供切换源表单，所有写 payload 均不写 `equity_source`。
- futures 时市场按钮「币安美股永续」，来源徽标与说明明确股票/ETF USDT 永续实际成交、非美股现货、有价差；数字货币保持币安现货。`binance-equity-perp-last` 报价与评估价格显示 USDT，行内保留实际feed说明；不把公开参考或指数价伪装为真实永续成交。
- `#alpaca-credentials` 包住标题/徽标/两项输入/说明整块；futures 时整块 hidden、输入 disabled，不验证或发送隐藏凭据。连接页 `#equity-connection-hint` 明确币安公开接口无需API密钥。Alpaca模式保留原凭据与公开参考警报提示。
- futures 股票快捷/批量/完整列表输入支持 QQQ、qqq、QQQUSDT、QQQ/USDT、QQQ USDT、QQQ-USDT、全角别名，提交plain QQQ；数字货币不剥USDT，Alpaca模式点/短横线class代码保持。已保存suffix身份不因读入或无关运行保存而隐式迁移。
- 所有四条保存路径（运行、观察、逐标的警报、命名目标）读回均核对来源与原baseline完全相同；相同revision但换源仍拒绝成功、保留草稿、锁重复提交，不切换徽标或红绿按钮。其他认证/BigInt/模态/命名通知安全契约不变。
- DOM新增五项测试，逐项行为RED→最小实现→GREEN；最终 **111/111 PASS，0 fail/skip/cancel**（原106项全部保留），日志 `/home/wengyanling----/.hermes/cache/scratch/v051-ui-final.txt`。真实三份assets+合成API fixtures，不代表真实币安行情或电话验证。

## v0.6.0 真实币安股票公开报价

- `equity_source` 增加 `binance_stocks`；原 `alpaca|binance_futures` 不改变，未知值仍拒绝。内部 market 仍为 `alpaca`，四条保存路径继续核对 source，浏览器不提交 source 或主动降级。
- 股票模式按钮「币安美股（股票）」；来源说明为币安股票公开 WebSocket 流，非永续、非 bStocks 代币，无需 API 密钥或券商凭据。`#alpaca-credentials` 整块隐藏、输入禁用、排除 dirty/验证/payload；原 Alpaca 行为不变。
- `binance-stock-midpoint` 显示 USD「买卖报价中间价」，不是最新成交价。行内 `.stock-bbo` 显示真实 bid/ask、`.stock-session` 显示 phase/trading_status；阶段 ON/PRE/O/POST/C 为隔夜/盘前/盘中/盘后/休市，缺失或未知不编造盘中。报价时间只取 quote_time（包括仅有 last_results 的兼容路径），不以状态刷新或采集时间代替。无效/零/负 BBO 与参考价显示 `—`。
- `#stock-history-note` 说明中间价历史从现在持续积累落盘，1h/1d/7d 等须对应窗口足够后生效，无历史回补、不借永续/别源。股票 warming_up 徽标/行状态/窗口 tooltip 为「积累股票历史（需 1 小时/1 天/7 天）」。无有效历史不显示涨跌百分比（即使传来 change_percent=0）；有效平盘仍可显示真实 0%。
- `market_closed|market_halted|disconnected|stale` 在行与结果徽标明确标警告，不当作正常观察。有效旧报价可保留，但注明「保留报价 · 当前不可评估」及原报价时间。前端不决定交易许可或触发通知，依赖后端验证过的 feed/status。
- 普通股票代码保留点/短横线及 USDT 后缀身份；仅显式 `QQQ/USDT` 作为输入别名转 QQQ。加载或无关保存不迁移 QQQUSDT/USDT 等已保存身份；原 futures 的广义别名兼容不变。
- 保留逐标的模态、命名目标、readback 后红转绿、独立草稿和通知确认安全；股票保存不要求 Alpaca。新增股票合成 DOM 覆盖来源、BBO/全部阶段/实际时间、warmup、异常状态、隐藏凭据、精确身份、四路径 source mismatch、无效参考与真实平盘。

- 本轮实际全量 **120/120 PASS，0 fail/skip/cancel**（原111项全部保留，新增9项股票测试）；日志 `/home/wengyanling----/.hermes/cache/scratch/v060-ui-final.txt`。8项新增行为观察到预期 RED 后最小实现 GREEN；四保存路径 source guard 为已有实现的新增回归覆盖（首跑 GREEN），不冒称新 RED。两文件 `node --check` 及限定前端 `git diff --check` 退出0。此前90秒基线运行被外部超时中断，最终以完整156.9秒全量成功为准。

## v0.6.1 会话内警报复制 / 粘贴

- 以 `ALERT-COPY-V061.md` 为契约。已配行在警报旁显示「复制」，未配保留红色警报入口（title 明示「自定义设置」）并给「粘贴配置」，移除始终末位；已配不提供粘贴覆盖。
- `state.alertClipboard` 只含安全 baseline 策略字段、webhook_id、来源 market/symbol/source；复制忽略源未保存草稿，不发送请求、不产生 dirty，不接触系统剪贴板或持久存储。仅接受 1..10 完整有效条件、唯一 ID、精确合法时长、已保存 configured 通知目标。
- 粘贴跨市场深拷贝至唯一目标草稿并打开模态，提示「来自 QQQ；已填入，点击保存才生效（包含通知目标，请核对）」。保留策略 ID、所有策略值及精确 webhook_id，不继承通知事件、冷却历史或模式开关。关闭不保存；自定义重新打开保留草稿；已有草稿（包括显式空条件）替换先 confirm，取消完整保留。
- 沿用正式模式可能电话的确认、独立 POST/revision/CSRF 与 GET 读回；未保存/读回未成功不得红转绿。复制快照可重复粘贴；源 baseline 删除/条件变化、equity_source 变化或目标失效时明确重新复制；时长用 `sameDuration` 纳秒语义比较，不因 `1h` 与 `1h0m0s` 误失效。相关通知目标的本会话 URL/header/name 已验证写入也会作废快照；未返回秘密且不可能检测其他会话「同 ID、相同安全元数据」的秘密替换，仍依赖既有 revision/读回冲突保护。
- copy/paste/custom 显示禁用与函数检查均覆盖 saving/watchSaving/loading/loggingOut/conflict/webhookTesting；401/logout/新登录/applySettings 清空复制内存。其他已验证保存不无条件清空。非存在目标或已配置目标的程序点击不能绕过限制。
- 新选择器：`[data-copy-alert-symbol]` / `[data-paste-alert-symbol]` / `#alert-copy-message` / `.watch-actions`；自定义仍为 `[data-alert-symbol]`。模态及保存选择器不变。刷新保留 copy/paste/alert 焦点，不抢 modal 焦点；动作 flex-wrap、触控高度至少40px；390px实际溢出与触控布局由父真实浏览器核验，jsdom不声称布局证明。
- 严格纵向 RED→GREEN 共9个新增行为切片；正式粘贴确认/精确路由/读回及删除来源/缺失目标两项首次 GREEN，明确只计新增回归覆盖。最终真实三份assets + 合成API DOM全量 **131/131 PASS，0 fail/skip/cancel**，原120项完整保留、新增11项；日志 `/home/wengyanling----/.hermes/cache/scratch/v061-ui-final.txt`（128211.942322ms）。另 `node --check` 两文件及限定 assets `git diff --check` 退出0。未调用生产/真实通知；Go、版本、真实浏览器、独审与部署由父负责。

## v0.7.0 自适应行情信息层级（冻结结构）

- 以根目录 `UI-REFRESH-V070.md` 为 JS/HTML 与 CSS 共享结构。保留一个 `#watch-table`，thead th 与 tbody 行头/数据单元格统一 `data-column=symbol|price|change|status|actions`；行头 `scope=row`，数据单元格均有中文 `data-label`。窗口标签仅在属性中，不改变真实涨跌 `textContent`。原排序按钮与 action 选择器、顺序、事件与安全 guard 不变；thead `aria-label="行情排序"`，由 CSS 转为小屏排序工具条，不复制移动 DOM。
- 主价为 `td.quote-cell > .quote-price`，旁边`.quote-stamp`直接显示真实源报价时分秒、datetime保存完整源值、title显示完整日期。原生 `details.quote-details > summary`「报价详情」默认关闭，保留完整原报价时间 `.quote-time`、BBO `.stock-bbo`、阶段/交易状态 `.stock-session`、feed 与保留报价说明。报价时间仍只取 `quote_time`，不使用轮询、采集、本地当前时间代替；缺失报价保持 `—`，不新增虚假详情或价格。
- 每次重绘只读取当前相同 market 的现存行 `details.open`，以 symbol 在本次渲染临时 Set 恢复；summary 焦点同样按行恢复，不抢模态/其他输入焦点。没有跨行全局缓存或浏览器存储；切市场、显式重载、移除行、退出登录自然清理，200 次真实 DOM 状态刷新覆盖展开与键盘焦点。
- `.row-status > .status-primary + .status-secondary + .sr-only`：可见部分去重并合并历史为「积累历史：1小时、4小时、1天」，不是剩余倒计时。断线/停牌/休市/未知/过期/数据错误优先，阈值、参考冲突、公开参考边界、未配警报与缺失窗口仍可见，不藏进详情或 title；原唯一完整诊断字符串留 `.sr-only` 兼容诊断与既有断言。有效 observed 不写成 triggered。
- 登录说明改为逐标的警报与通知目标，不再误导为统一策略。市场来源与股票历史积累边界仍保留原 ID 与说明。未改 API、secret、copy/paste、CSRF、readback、独立草稿或通知确认流程。
- 严格纵向 TDD：原生详情、200 次刷新/焦点、单 DOM 响应语义、可见告警层级、登录/排序说明共 5 个切片均观察到行为 RED→GREEN；缺失行情/真实平盘、原始时间/模态焦点/退出清理为 2 项首跑 GREEN 的新增回归覆盖，不冒称 RED。原 131 项完整保留；因表头新增同名属性，旧数据断言仅收窄为 `td[data-column]`；导航触控由精确 44px 改为不少于 44px（新样式实际 46px），不删除功能断言。
- 最终三份真实 assets + 合成 API DOM 全量 **138/138 PASS，0 fail/skip/cancel**，耗时 `122159.02852ms`；原 131 项与新增 7 项程序计数核对一致。日志 `/home/wengyanling----/.hermes/cache/scratch/v070-ui-final.txt`。`node --check` 两文件、限定四个交付文件 `git diff --check` 退出 0。JS/HTML/DOM 测试在此冻结。
- 父最终测试依赖存放在稳定的`~/.cache/market-watch-qa/node_modules`，运行`NODE_PATH=/home/wengyanling----/.cache/market-watch-qa/node_modules node --test tests/frontend/ui.test.cjs`，避免scratch自动清理中断。浏览器八尺寸/文字缩放/20标的10窗口压力、视觉、Go和部署均已父实测，见`tests/frontend/QA-UI-V070.md`及`data/ui-refresh-v070-deployment-report.json`。

## 测试与范围

实际DOM测试加载三份真实assets，fetch为明确合成fixtures，不是实盘/API/电话证明。保留原81项认证/CSRF/只写秘密/Webhook确认/未知不重试/BigInt时长/单纳秒差异/cache epoch+revision/输入兼容安全基线；仅迁移旧「快捷添加草稿」「必须策略/密钥」断言。新增观察即时核对、模态逐币隔离、红绿按钮、命名目标、写读不符、并发/预读revision竞态、未知电话结果、401、引用删除及独立草稿回归。

运行：
`NODE_PATH=/home/wengyanling----/.cache/market-watch-qa/node_modules node --test tests/frontend/ui.test.cjs`
另运行 `node --check` 两个JS文件及 `git diff --check`。

最终实际全量结果 **106/106 PASS，0 fail/skip/cancel**（日志 `/home/wengyanling----/.hermes/cache/scratch/observe-ui-final.txt`）；app.js/ui.test.cjs `node --check` 与限定资产 `git diff --check` 退出0。父浏览器发现「保存BTC警报再关闭导致通知测试始终禁用」：根因独立dirty使用字符串JSON比较，服务端规范 `1h→1h0m0s` 被误判未保存；新增实际DOM RED并改用原BigInt精确时长同义比较，最终全量GREEN。命名测试点击本身先GET当前目标状态，确认后才POST，无需猜先手动刷新。

本代理不改Go/版本/生产、不读取生产秘密、不发送真实Webhook；真实Chromium、候选后端联调、独审与部署由父代理执行。未实现自动快捷默认关注，不能假装添加过用户未选标的。
