# 连接 Wi-Fi 后配置模型客户端

使用管理员分配的个人密码连接 Wi-Fi。账号需要已开通模型。Windows、macOS 和 Linux 电脑进入入网欢迎页后会看到配置面板。系统可能只发网络提示，也可能跳过检测。遇到这种情况，或系统内置窗口不支持下载，请在电脑浏览器打开并收藏 [一键配置](http://192.168.8.1:18885/#setup)。

入网提示沿用现有的 30 秒窗口。用户可以跳过配置并继续上网。直达链接在窗口结束后仍然有效。普通的[用量页面](http://192.168.8.1:18885/)保留手动入口。移动端不自动打开配置面板。

## 下载、预览和确认

1. 确认推荐的操作系统，必要时手动切换，下载对应的配置工具。
2. Windows x64 用户双击下载的 `.exe`。macOS 和 Linux 用户在下载目录打开终端，用下表中的命令运行脚本。三端都无需安装 Node.js、Bun 或 Go。
3. 输入当前个人 Wi-Fi 密码。终端会隐藏输入。配置工具向路由器校验密码，读取账号可用的模型，再检测本机客户端。
4. Windows 检测到 Codex 时，如需把普通 `codex` 切换到路由器，请输入一个授权模型 ID。直接回车会保留原默认配置。切换后使用 `codex -p original` 回到原供应商。
5. 查看各客户端的配置文件、启动方式和手动操作提示。输入 `y` 后统一写入，直接回车会取消。关闭并重新打开客户端，按终端提示选用新模型或运行专用启动器。

| 系统 | 启动方式 |
| --- | --- |
| Windows x64 | 双击 `raytone-setup-windows.exe` |
| macOS | `sh ./raytone-setup-macos.sh` |
| Linux | `sh ./raytone-setup-linux.sh` |

macOS 和 Linux 脚本使用 `uname` 识别 x86_64 或 ARM64，通过 `curl` 或 `wget` 从本机连接的路由器下载约 6 MiB 的 Go 程序，再使用 `sha256sum` 或 `shasum` 核对脚本内的 SHA-256。下载或校验失败时停止，正常退出后删除临时目录。路由器版本更新后，若校验失败，请从当前配置页重新下载脚本。恢复时也需要连接有下载权限的 Wi-Fi。

配置工具只适合可信局域网。下载和本地 API 使用 HTTP。脚本和校验值来自同一台路由器，校验只能检查文件与脚本是否匹配。个人 Wi-Fi 密码同时用作 API Key，确认后会以明文存入本机配置或启动器使用的凭据文件。请保护配置目录和备份，避免同步到云端或提交到代码仓库。切换 Wi-Fi 后请先确认当前路由器身份再使用这些配置。

Windows 测试版尚未签名。请通过可信渠道向管理员核对文件的 SHA-256，遵守单位安全策略。若看到旧版 .ps1 或 .cjs 命令，请刷新配置页重新下载。双击独立版时，文件名带编号或下载目录更改都不影响运行。

若单位策略限制运行配置工具，可在支持本地直连的客户端中手动设置 Base URL 为 `http://192.168.8.1:18885/v1`，按用量页面选择模型。请勿向外部服务提供个人 Wi-Fi 密码。

[查看客户端清单、配置位置和恢复方法](setup-clients.md)

## 接口和边界

- 脚本固定请求 `GET /v1/models`，不跟随跳转。可写入的公开模型 ID 长度为 1 到 128，首字符为英文字母或数字，后续允许英文字母、数字以及 `._/@+-`。其他 ID 不会写入工具生成的文件。
- 路由器应用将 `POST /v1/responses` 和 `POST /v1/messages` 的文本及常用工具调用转换为 Chat Completions。已有的 `/v1/chat/completions` 支持分段纯文本。三个入口共用原来的 Wi-Fi 会话、模型授权、额度和审计流程。
- 兼容层不提供图片、服务端对话存储、内置联网搜索或命名空间工具。可选的内置工具声明会被忽略，强制要求不支持的工具时请求会失败。Codex 的 `/v1/responses` 最多接收 4 MiB 的 JSON 请求体。遇到 413 时可先用 `/compact` 压缩会话或减少工具输出。`/v1/messages` 和 `/v1/chat/completions` 的请求体上限仍为 256 KiB。单次输出上限仍为 32,000 个 Token。模型的上下文窗口按 Token 计算，请求体大小按字节计算。
- 网页只识别系统并提供文件。客户端检测和写入都在用户主动运行配置工具后执行。不会安装常驻程序，不会改写 OpenWrt 或 Magpie 配置。

## 构建和发布

在有 Python 3 和 Go 的构建机上运行以下命令。

~~~sh
python3 -B tools/build_setup.py /tmp/raytone-setup
~~~

这条命令会生成 Windows x64、macOS x64 和 ARM64、Linux x64 和 ARM64 五份只读文件，文件名为 `setup-<SHA256>.bin`。标准输出是一行平台与摘要清单。将这行清单作为链接参数 `-X main.setupPackageDigests=<清单>` 追加到 edgeadmin 原有的构建参数中。先将五份文件以权限 `0444` 放到设备上 edgeadmin 所在目录，再更新应用。缺少文件、文件可写或校验失败时，页面会隐藏配置入口。所有下载都要通过原有 Wi-Fi 会话和模型授权检查。

配对管理机的本地工具 `python3 -B pilot/update_edge.py` 会构建并发布这五份程序和应用。生产客户端不需要构建工具。

## 回归验证

| 需要保持的行为 | 测试 |
| --- | --- |
| 有权限的桌面端在欢迎期或通过直达链接打开一次面板。日常刷新、移动端和无权限用户不触发 | `TestSetupEntryProperties`、`TestLandingCompactEntryAndSingleDialogInvariants` |
| 仅已授权的局域网会话可下载。所有用户获得相同的静态脚本，封装保留命令参数和退出状态 | `cmd/edgeadmin/setup_test.go` |
| 未确认不写入，同一配置重复执行无改动。保留个人配置，恢复时拒绝覆盖后续编辑 | `cmd/raytone-setup/setup_test.go`、`cmd/raytone-setup/continue_test.go`、`cmd/raytone-setup/codex_test.go` |
| 身份、路由和额度检查继续生效。只合并纯文本，流式输出保持相同 ID，中途失败不会报告完成 | `internal/agentapi/compat_test.go` |

在仓库根目录运行 `go test ./...`。可选的 Node.js 仅用于测试页面内的浏览器脚本。在 macOS 或 Linux 构建机上运行 `python3 -B -m unittest discover -s tools -p test_setup.py`，用空 PATH、临时用户目录、本机程序和模拟模型接口检查隐藏输入、直连、确认写入、取消、重复运行和恢复。Windows 双击运行和系统入网提示仍需在 Windows 电脑上验收。
