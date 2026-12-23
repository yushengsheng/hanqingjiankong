# 前端回归测试

测试加载实际部署的 HTML、CSS 和 JavaScript。API 请求由本机合成数据响应，独立于运行中的服务、真实凭据和外部行情，测试不会发送 Webhook、Telegram 或电话通知。

## 运行

在项目根目录执行以下命令。生产前端无 npm 依赖。DOM 测试需要 jsdom，浏览器测试还需可用的 playwright-core 和 Chrome。可用 MW_CHROME 指定浏览器程序路径。

```sh
npm install --prefix tests/frontend --ignore-scripts
python3 scripts/build_frontend.py
npm --prefix tests/frontend run check
npm --prefix tests/frontend test
npm --prefix tests/frontend run test:chromium
```

已安装依赖时可跳过安装。构建脚本按 [源码清单](../../frontend/README.md) 生成前端资源，测试前先检查本地生成物是否与源码一致。

## 覆盖范围

- 币安现货默认打开全部币种。自选观察用例显式切到自选，美股区分别验证币安股票公开报价与股票永续合约行情。
- 自选按市场分别保存交易代码。警报按标的独立设置，支持多条件、暂停、复制、批量操作和模板。检查跨页草稿、版本冲突、写后读回和会话过期。
- Webhook 测试绑定到选定渠道。Telegram 用例覆盖初始停用、只写凭据、替换部分配置、独立测试、重复提交、限流和发送结果未知。
- 状态刷新用例核对北京时间、历史详情、只读诊断和离线提示。浏览器套件额外检查不同宽度与字号下的布局、键盘操作，以及本机模拟服务的 gzip 解压。
