# v0.3.2 Webhook状态与测试验收

## 真实状态

只读生产API确认Webhook已配置、dry_run=true、runtime也演练。没有调用生产Webhook，没有关闭演练。

## 父代理实际验证

- 全仓Go test/vet/race通过，静态构建v0.3.2成功；81项前端实际assetsDOM测试通过，保留64项既有输入兼容/安全/状态行为。
- 独立scratch账号/配置/空关注池启动候选服务127.0.0.1:18545。测试地址只指向127.0.0.1:18546本地接收器，不使用用户电话地址；通过loopback桥接在真实Chromium里验证同源CSP下实际API流程。
- 页面明确显示「已保存·仅保留，不回显」「演练中：自动通知关闭」，输入placeholder提示留空不变。
- 取消真实请求确认后receiver计数0；确认后连续点两次，receiver最终仅1次请求。
- 返回test=true、market=test、symbol=TEST、人工测试说明、数值0为不适用；事件ID与Idempotency-Key一致。
- POST成功后GET状态核对，显示「通知服务已接受HTTP请求，电话是否拨通请自行确认」及事件/时间/60秒冷却；地址输入仍为空，dry_run仍true。
- 390px页面scrollWidth=390，无整页溢出。
- 后端localhttptest覆盖认证、CSRF、origin、confirm/revision、一次发送、32项有界缓存、重复ID、冷却并发、网络释放锁、配置不变、HTTP拒绝/未知、无重定向和秘密不泄露。普通告警省略可选test/message字段。

## 验收边界

人工测试只证明本地链路和HTTP接受，不证明用户电话拨通。上线仅替换程序并读取状态，生产Webhook测试次数必须为0。演练阻止自动通知，但用户点击确认人工测试会发真实请求，可能电话/费用。last_test内存记录重启清空，配置不清空；旧revision记录不代表当前地址。
