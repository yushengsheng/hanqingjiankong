# 本地开发

在仓库根目录运行：

```sh
make dev
```

命令会生成前端产物、编译保留调试符号的 `v0.10.2-dev` 程序，并以前台方式启动。首次启动会自动在本机浏览器打开账户设置页，直接填写用户名、密码和确认密码；保存后进入登录页面，没有默认账号密码。首次访问需在浏览器的证书提示中确认本机自签证书。服务只监听本机回环地址。

用户名不限制字符格式，账号密码不设专门的长度要求；只需非空，且两次密码输入一致。设置完成后请保存自己的账号密码，再通过 <https://127.0.0.1:18724> 登录。

若首次设置页未自动打开，或尚未保存便刷新、关闭了页面，另开终端执行：

```sh
make dev-setup
```

命令仅在本机浏览器重新打开一次性设置页，不在终端输出设置令牌或账号密码。设置完成后该链接失效，重启不会重新要求设置。

首次运行会从示例创建私有的 `config.local.yaml`，仅将数据库移入 `data/local/`，保留默认演练模式。登录哈希、证书、面板状态和数据库也只使用独立的本地开发目录。后续启动保留已有配置和运行数据；证书部分缺失时会停止，不自动覆盖。不要将登录资料、设置链接或本地运行数据提交到 Git。

## 修改、重启与调试

[架构与扩展指引](ARCHITECTURE.md)列出了各功能的代码入口、共用规则和回归测试。

- 浏览器按 F12（macOS Chrome 可按 Option+Command+I）打开开发者工具，查看页面、网络请求和控制台。
- JavaScript 源码在 `frontend/`，HTML/CSS 在 `internal/webpanel/assets/`。这些文件由 Go 内嵌；修改后在运行终端按 Ctrl+C，再运行 `make dev` 重新构建和启动，刷新浏览器。当前没有热更新。
- Go 源码修改后同样重启 `make dev`；仅构建而不启动可运行 `make dev-build`，程序输出为 `bin/market-watch-dev`。
- 前台终端按 Ctrl+C 停止当前开发服务，或另开终端运行 `make dev-stop`。重启可依次运行 `make dev-stop`、`make dev`，沿用本地配置和登录信息。

开发脚本记录本次实例的 PID；停止命令会核对该进程的完整可执行路径，仅对本项目的开发程序发送正常退出信号。重复启动会提示实例已运行，失效的进程记录会自动清理。

开发构建使用 `-gcflags='all=-N -l'` 保留断点调试所需信息。需要 Delve 或编辑器断点调试时，调试该开发程序，并沿用开发脚本中的本地配置、监听地址和登录参数；不使用剥离符号的生产构建。

## 依赖与工具链

需要 Go 1.27 或更新版本、Python 3 和 make；首次启动使用系统 OpenSSL 生成本机自签证书。优先使用项目中的 `bin/.toolchains/go/bin/go`，不存在时使用 PATH 中的 Go；开发脚本不安装或自动升级工具链。Go 模块缓存位于 `bin/cache/go`，编译缓存位于 `bin/cache/go-build`。首次构建需要网络下载 `go.mod` 已声明的依赖。

直接执行 Go 测试或在编辑器调试前，可在仓库根目录设置同一工具链和缓存：

```sh
export PATH="$PWD/bin/.toolchains/go/bin:$PATH"
export GOPATH="$PWD/bin/cache/go"
export GOCACHE="$PWD/bin/cache/go-build"
export GOTOOLCHAIN=local
go test ./...
```

生产页面无需 Node.js。开发前端测试需 Node.js 18 或更新版本；首次安装：

```sh
npm install --prefix tests/frontend --ignore-scripts
npm --prefix tests/frontend run check
npm --prefix tests/frontend test
```

更多前端测试说明见 [前端测试文档](../tests/frontend/README.md)。行情展示仍依赖上游网络与权限；页面可访问不代表所有行情源均可用。保持演练模式，未配置生产通知凭据时进行本地调试。

## 界面验收

宽屏和窄屏均使用左上角的折叠菜单。点击三横线按钮展开，选中页面、点击菜单外部或按 Esc 收起。链接较多时可在菜单内上下滚动。首次设置和登录页面的资源也由本地程序提供。

浏览器用合成数据与隔离 Chrome 验证七个菜单入口、首次设置、登录、警报编辑及跨页草稿。覆盖桌面和手机宽度、字号放大、触屏、空态与错误状态，不读取真实账号或调用外部通知。

本机使用忽略目录 `bin/ui-qa/` 中的 Playwright Core 和已安装的 Chrome 运行全部浏览器测试。

```sh
NODE_PATH="$PWD/bin/ui-qa/node_modules:$PWD/tests/frontend/node_modules" \
MW_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' \
npm --prefix tests/frontend run test:chromium
```

截图和 JSON 结果保存在忽略的 `tests/frontend/evidence-ui-polish/`。触屏与强制颜色使用浏览器模拟，未使用实体手机。
