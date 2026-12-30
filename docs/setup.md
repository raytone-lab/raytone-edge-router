# 连接 Wi-Fi 后配置模型客户端

使用管理员分配的个人密码连接 Wi-Fi。账号需要已开通模型。Windows、macOS 和 Linux 电脑进入入网欢迎页后会看到配置面板。系统可能只发网络提示，也可能跳过检测。遇到这种情况，或系统内置窗口不支持下载，请在电脑浏览器打开并收藏 [一键配置](http://192.168.8.1:18885/#setup)。

入网提示沿用现有的 30 秒窗口。用户可以跳过配置并继续上网。直达链接在窗口结束后仍然有效。普通的[用量页面](http://192.168.8.1:18885/)保留手动入口。移动端不自动打开配置面板。

## 下载并打开

确认页面推荐的系统，也可手动选择。各版本均可独立运行，无需安装 Node.js、Bun 或 Go。

| 系统 | 下载包 | 打开方法 |
| --- | --- | --- |
| macOS，Apple 芯片和 Intel 通用 | `raytone-setup-macos.zip` | 解压后双击「Raytone Setup」 |
| Linux，Intel 或 AMD 64 位 | `raytone-setup-linux-amd64.tar.gz` | 解压到个人目录，双击「Raytone-Setup」 |
| Linux，ARM64 或 AArch64 | `raytone-setup-linux-arm64.tar.gz` | 解压到个人目录，双击「Raytone-Setup」 |
| Windows x64 | `raytone-setup-windows.exe` | 双击后按窗口提示操作 |

Linux 用户可在下载前切换「处理器」。不确定时，请查看系统设置中的处理器信息。请先完整解压，再从文件管理器打开程序。双击无反应时，可检查文件属性中的「允许作为程序执行」，再右键选择「作为程序运行」。桌面环境需要默认浏览器及 `xdg-open` 或 `gio`。

浏览器向导会按浏览器的语言偏好显示中文或英文。点击右上角的「English」或「中文」即可切换，当前输入、模型选择和预览都会保留。允许保存 Cookie 时，同一浏览器下次打开向导会记住你的选择。

Windows 窗口和各平台的 `--cli` 模式会读取终端的语言设置。Windows 未设置语言环境变量时会使用系统显示语言。可设置环境变量 `RAYTONE_SETUP_LANG=en` 或 `RAYTONE_SETUP_LANG=zh-CN` 指定终端语言。

## 预览和确认

1. macOS 和 Linux 会自动打开本机浏览器向导。输入当前个人 Wi-Fi 密码，点击「检测客户端」。程序向路由器校验密码，获取授权模型，再检测本机客户端。预览不会写入文件。
2. 查看各客户端的状态，展开文件列表检查将要更改的路径。如果希望普通 `codex` 默认走路由器，请在「Codex 默认模型」中选择一个授权模型。首次配置也可保留当前默认设置，之后使用专用启动器。
3. 点击「确认配置」后，程序会先备份再写入。点击「取消」可放弃预览。请按完成页提示重新打开客户端或使用专用启动器。向导只监听 `127.0.0.1` 的临时端口，关闭页面或超时后会退出。如需再次配置，请重新打开程序。
4. 如需撤销，重新打开程序，在首页选择「恢复本机备份」。恢复无需联网，也无需再次输入密码。

Windows 在窗口中隐藏密码输入，检测到 Codex 时可输入模型 ID 或直接回车保留原设置。预览后输入 `y` 确认，直接回车取消。运行前请在文件属性中检查数字签名是否有效，并核对发布者与发布说明一致。旧版脚本已下线，请从当前页面下载对应程序。

下载和路由器 API 使用局域网 HTTP，请只在可信 Wi-Fi 下使用。个人密码同时用作 API Key，确认后会以明文存入本机配置或启动器使用的凭据文件。请保护配置目录和备份，避免同步到云端或提交到代码仓库。切换 Wi-Fi 后请先确认路由器身份。

若单位策略限制运行配置工具，可在支持本地直连的客户端中手动设置 Base URL 为 `http://192.168.8.1:18885/v1`，按用量页面选择模型。请勿向外部服务提供个人 Wi-Fi 密码。

[查看客户端清单、配置位置和恢复方法](setup-clients.md)

## 查看请求来源

在「模型用量 → 请求明细」查看客户端，展开单条请求可查看版本和接口。旧记录和无法识别的请求在客户端列显示「—」。

新版配置工具会在 Codex、OpenCode、OMP、Pi、OpenClaw 的 Raytone 供应商配置和 Claude Code 的独立配置中添加 `X-Raytone-Client`，保留已有的自定义请求头。已配置的电脑可以重新运行工具。没有声明时，路由器只识别明确的客户端产品标识。网页试用由路由器直接标记。

客户端标识可由发送方自行设置，仅用于查看来源。账本只补充规范化名称、版本和接口路径，不保存原始请求头或提示词，不影响授权和用量计算。

## 接口和边界

- 配置程序固定请求 `GET /v1/models`，不跟随跳转。可写入的公开模型 ID 长度为 1 到 128，首字符为英文字母或数字，后续允许英文字母、数字以及 `._/@+-`。其他 ID 不会写入工具生成的文件。
- 路由器应用将 `POST /v1/responses` 和 `POST /v1/messages` 的文本及常用工具调用转换为 Chat Completions。已有的 `/v1/chat/completions` 支持分段纯文本。三个入口共用原来的 Wi-Fi 会话、模型授权、额度和审计流程。
- 兼容层不提供图片、服务端对话存储、内置联网搜索或命名空间工具。可选的内置工具声明会被忽略，强制要求不支持的工具时请求会失败。
- 三个入口的 JSON 请求体上限均为 8 MiB（8,388,608 字节）。已知长度超过上限的请求会直接返回 413。对其余超过 256 KiB 或长度未知的请求，路由器在读取前校验 Wi-Fi 授权，解析成功后再次校验。超限时错误信息包括接口路径、请求大小或已读字节下界及上限，不截断内容或扣除额度。可压缩会话、减少工具输出后重试，Codex 可使用 `/compact`。
- Chat Completions 保留客户端传入的推理和采样参数。Responses 的 `reasoning.effort` 与 Messages 的 `output_config.effort` 会转换为 `reasoning_effort`。若同时指定了不同的推理等级，请求会返回 400。兼容层还会转发显式设置的 `thinking`、`enable_thinking`、`thinking_budget`、`temperature`、`top_p`、`top_k` 等字段。具体支持范围由上游模型决定。
- 单次输出上限仍为 32,000 个 Token。模型的上下文窗口按 Token 计算，请求体大小按字节计算。
- 网页只识别系统并提供文件。客户端检测和写入都在用户主动运行配置工具后执行。不会安装常驻程序，不会改写 OpenWrt 或 Magpie 配置。

## 构建和发布

开发时，在有 Python 3 和 Go 的构建机上运行 `python3 -B tools/build_setup.py /tmp/raytone-setup`。默认构建的 macOS 包仅供开发测试，在 macOS 上使用临时签名。正式发布包需在 macOS 上使用 Apple Developer ID 和 hardened runtime 签名并提交 Apple 公证；通过后把公证票据附到应用再重新压缩。签名与公证独立于本仓库的构建命令。

Windows 开发包未签名。将构建清单中 `windows-amd64` 对应的文件复制到 Windows 签名机，命名为 `raytone-setup-windows.exe`。核对文件 SHA-256 后，使用代码签名证书和 SHA-256 时间戳签名；执行 `signtool verify /pa /all /tw /v raytone-setup-windows.exe` 确认无错误和警告，核对发布者及时间戳，再用 `Get-FileHash -Algorithm SHA256 raytone-setup-windows.exe` 记录成品摘要。

在仓库外的受限本地目录保存已公证的 `raytone-setup-macos.zip`、已签名的 `raytone-setup-windows.exe` 和签名机提供的纯摘要文件 `raytone-setup-windows.sha256`。构建命令会按摘要核对成品，并逐字节比对当前构建与签名包的程序内容，仅允许签名涉及的 PE 校验和、证书目录和附加的证书表不同；Windows 信任链和时间戳由签名机验证。签名后的正式构建命令如下：

~~~sh
python3 -B tools/build_setup.py /tmp/raytone-setup \
  --macos-archive "$MACOS_ARCHIVE" --macos-team-id "$APPLE_TEAM_ID" \
  --windows-exe "$WINDOWS_EXE" --windows-sha256 "$(cat "$WINDOWS_SHA256_FILE")"
~~~

`MACOS_ARCHIVE`、`WINDOWS_EXE`、`WINDOWS_SHA256_FILE` 是上述受限目录中的文件路径；`APPLE_TEAM_ID` 是签发该 macOS 应用的 Apple Developer Team ID（10 位大写字母或数字），提供 `--macos-archive` 时必须提供。构建会核对应用结构、权限、团队签名、公证票据、图标、Info.plist 和两个架构的 Go 构建 ID。若程序源码、依赖或工具链变更导致构建 ID 不匹配，请重新签名和公证当前版本。成功后会原样采用已验证的 ZIP。

输出目录有四份按内容命名的只读文件 `setup-<SHA256>.bin`，分别对应 `windows-amd64`、`macos-universal`、`linux-amd64` 和 `linux-arm64`。将标准输出的单行清单作为链接参数 `-X main.setupPackageDigests=<清单>` 追加到 edgeadmin 的构建参数中。Windows 配置向导的预期发布者通过 `-X main.windowsSetupPublisher=<发布者>` 配置，留空时只提示核对数字签名。先将四份文件以权限 `0444` 放到设备上 edgeadmin 所在目录，再更新应用。若清单不完整、文件缺失、可写或校验失败，页面会隐藏配置入口。所有下载都要通过原有 Wi-Fi 会话和模型授权检查。

## 回归验证

| 需要保持的行为 | 测试 |
| --- | --- |
| 有权限的桌面端在欢迎期或通过直达链接打开一次面板。日常刷新、移动端和无权限用户不触发 | `TestSetupEntryProperties`、`TestLandingCompactEntryAndSingleDialogInvariants` |
| 仅已授权的局域网会话可下载。完整下载和断点续传均检查权限。仅提供清单中的四份程序 | `cmd/edgeadmin/setup_test.go` |
| Mac 通用包和两种 Linux 包须匹配目标架构并保留可执行权限 | `tools/test_setup.py` |
| 未确认不写入，同一配置重复执行无改动。保留个人配置，恢复时拒绝覆盖后续编辑 | `cmd/raytone-setup/desktop_test.go`、`cmd/raytone-setup/setup_test.go`、`cmd/raytone-setup/continue_test.go`、`cmd/raytone-setup/codex_test.go` |
| 身份、路由和额度检查继续生效。只合并纯文本，流式输出保持相同 ID，中途失败不会报告完成 | `internal/agentapi/compat_test.go` |

在仓库根目录运行 `go test ./...`。可选的 Node.js 仅用于测试页面内的浏览器脚本。在 macOS 或 Linux 构建机上运行 `python3 -B -m unittest discover -s tools -p test_setup.py`，用空 PATH、临时用户目录、本机程序和模拟模型接口检查隐藏输入、直连、确认写入、取消、重复运行和恢复。各平台的双击启动、系统入网提示和默认浏览器行为仍需在对应桌面上验收。
