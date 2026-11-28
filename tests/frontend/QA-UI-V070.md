# v0.7.0 自适应观察工作台验收

## 范围
只重构表现层：Apple-inspired 中性白灰、系统字体、紧凑桌面表格与小屏单DOM卡片。逐标的警报、复制/粘贴、独立草稿/保存、CSRF/revision/source校验、行情口径、通知模式及秘密不变。新增微信通知为独立只读事件sidecar，单独记录于WEIXIN-ALERTS.md。

## 实际通过
- 全部138项前端DOM通过（原131保留+7新增），0失败/跳过/取消。最终日志：`$TMPDIR/ui-refresh-v070/full-dom-final.txt`。原7项涵盖native报价详情完整源数据、200次轮询开合/键盘焦点保持及跨市场/重载/移除清理、语义响应式标签/不复制操作、危险状态可见/历史去重、简单壳层/历史说明原文展开、不可用价格及真实平盘、无额外持久storage。
- 父全Go test/vet/race及go mod verify通过，生产CGO_ENABLED=0静态构建；最终HTML/CSS调整后webpanel/app测试重跑通过，JS语法和diff检查通过。
- 真实Google Chrome：320/375/390/768/1024/1280/1440/1920像素，无整页横向溢出、无行内按钮裁切，操作热区>=40px（主按钮44px）。默认3窗口股票桌面行高约94px，手机为单DOM卡片，排序独立标注。
- 200%实际文字放大，320/390/768/1440px无整页横向溢出/操作裁切。报价详情打开后真实刷新保持。
- 合成压力fixture明确标记，20标的、32字符长代码、10窗口、watching/stale/disconnected/market_halted/market_closed：320/390/768/1024/1440/1920无整页溢出；1024多窗口仅表格区域水平滚动。所有20行/10窗口完整存在、按钮裁切0。
- 弹层390px可内滚动到保存，ESC关闭；输入16px；连接页320/390/768/1440无整页横向溢出。实际页面无JavaScript异常。
- 独立只读审查`deleg_46d65acd`：7项用例通过、未发现注入/secret/persistent-storage问题；指出紧凑实际报价时间被默认折叠的P2，父补行为RED后恢复`.quote-stamp`可见源时间和完整日期title，保持原详情；针对7项、全138及全部浏览器尺寸/压力场景重跑通过。
- 隔离只读API使用安全线上快照，不携带Webhook URL/header，不允许任何POST；压力API仅在本地浏览器route覆写，无生产配置写入或电话通知。
- 视觉检查desktop/mobile/modal：未发现重大裁切/重叠；据检查将历史长说明折叠但保留可见生效前提、手机排序明确标注、涨跌标签增大、数字表头右对齐。明确保留断线/休市/过期/停牌等主视图警告，不只放详情或sr-only。

## 证据
`$TMPDIR/ui-refresh-v070/playwright-qa.json`、`stress-qa.json`、`v070-desktop.png`、`v070-mobile.png`、`v070-modal.png`、`v070-connections.png`；真实浏览器脚本`$TMPDIR/v070-playwright-qa.cjs`及`v070-stress-qa.cjs`。测试依赖存于稳定`~/.cache/market-watch-qa/node_modules`，不依赖24h会清理的scratch依赖。

## 上线门槛
独立审查完成后，仅替换程序嵌入资源，停服完整备份，保留部署前最新safe settings及managed/base秘密文件字节；读回版本、实际行情、正式通知模式及全部资源逐字节核对。生产不做Webhook人工测试。部署结果见`data/ui-refresh-v070-deployment-report.json`（存在并验证后才视为上线）。
