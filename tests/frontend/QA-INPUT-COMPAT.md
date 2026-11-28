# v0.3.1 输入兼容验收

## 改动

仅面板输入语义兼容：快捷/批量/完整列表/搜索统一代码canonical，币种大小写及`/ - _`和内部空白同义、全角ASCII窄化，股票保留类股点/短横线。重复按首次顺序合并并提示；不补计价币、不猜无分隔多交易对。时间支持大小写、空白、全角和中英文单位，数字支持全角/空白，阈值可带一个尾随%。账号名只trim首尾，密码、API密钥、URL、header值及策略ID保留原值。

后端只在typed面板Settings保存入口规范化代码及时间，JSON数值类型、配置YAML严格语义、CSRF/会话/凭据只写等边界未放宽。规范化之后仍必须通过原配置校验。

## 已实际执行

- 父代理运行64项实际assets DOM测试，全部通过；全仓Go test、vet、mod verify、race与静态CGO_ENABLED=0候选v0.3.1构建通过。
- 登录用户名首尾空白回归：RED401→GREEN200；密码增加空格或变大小写仍401，不自动修改密码。
- 后端10项输入兼容测试覆盖POST→GET/LoadManaged，代码canonical及去重、类股标点、所有时长、同义保存字节一致、secret/ID字节保留、非法输入拒绝、JSON类型/YAML仍严格。
- 用独立scratch配置/数据库/随机测试账号启动真实v0.3.1候选服务，只监听127.0.0.1:18545；浏览器通过本地桥接的合成会话调用这个真实API，不在浏览器填写任何密码、不使用生产配置写入。
- 真实Chromium从快捷框输入solusdt→SOLUSDT加入；btc/usdt、BTC USDT、全角ＢＴＣ＿ＵＳＤＴ均识别BTCUSDT并合并重复。真实POST保存+GET核对成功，scratch状态持久化canonical。
- 搜索btcusdt、btc/usdt、BTC USDT均只匹配BTCUSDT。
- 浏览器窗口输入` １ HOUR ３０ 分钟 `、阈值` ５．５ ％ `、轮询`３０ Seconds`，真实API读回分别为1h30m0s、5.5、30s，保存成功且配置同步。
- 390px页面scrollWidth=390，无整页溢出；已观察error/unhandledrejection/CSP violation为空。
- 测试只改scratch配置，生产关注列表、策略和演练模式尚未写入/改变。上线结果待发布后读回记录。

## 保留边界

- 独立首审发现的正号自定义时长、结构化指数数值语法问题已补RED→GREEN回归修复：正号可规范，结构化指数按字符串精确展开不舍入系数，512长度保护与纳秒溢出仍拒绝。最终定向独立复审通过。
- 已部署v0.3.1：设置读回及私有配置字节完全一致，运行中候选程序及公网assets一致；active/running、NRestarts=0，6条币安结果observed，仍演练。读回报告 `data/inputcompat-v031-deployment-report.json`，备份 `/home/wengyanling----/market-watch-backups/inputcompat-v031-20261019-162632`。

- 凭据大小写有意义，不做大小写兼容；不从btc擅自补USDT。
- 股票BRK.B与BRK-B不会合并；无分隔拼接多个完整代码不猜边界。
- 时间混合d+h仍明确拒绝（独立d、Go组合h/m/s可用）。
- 不进行真实电话测试，不开启正式通知。
