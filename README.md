# Raytone Edge Router

GL-MT6000（AX6000）上的 Wi-Fi 接入与本地模型网关。GL-MT6000 使用原版 OpenWrt 和官方 Magpie CLI；自研服务 `edgeadmin` 提供管理后台、无线账号、用户门户、模型接口和用量审计，普通网络流量由 OpenWrt 转发。所有定制都在本仓库内完成，不修改 OpenWrt 或 Magpie 源码。

## 功能

- 管理后台（LAN 5：<http://192.168.8.1:18882/>，独立管理 Wi-Fi：<http://192.168.9.1:18882/>）：无线账号与模型授权、每日额度、供应商密钥与模型选择、请求明细与用量对账、无线中继扫描与切换、独立管理 Wi-Fi 开关。
- 用户门户（<http://192.168.8.1:18885/>）：查看本人用量与剩余额度，并在可信局域网内提供 OpenAI 兼容接口：
  - `GET /v1/models`
  - `POST /v1/chat/completions`
  - `POST /v1/responses`
  - `POST /v1/messages`
- 按 Wi-Fi 接入身份校验账号与设备，API Key 使用个人 Wi-Fi 密码。每日额度按账号共享，默认 100,000,000 Token，上海时间零点重置；用量按网关返回的实际 Token 计量，包含流式转发、预留与对账。
- 一键配置工具 `raytone-setup`：检测并配置本机模型客户端，支持 macOS、Linux 和 Windows。
- 入网提示 `raytone-welcome`、无线中继切换 `raytone-uplink` 及其 OpenWrt 脚本。

## 目录

| 路径 | 说明 |
| --- | --- |
| `cmd/edgeadmin` | 路由器主服务，内嵌管理前端和用户门户 |
| `cmd/raytone-setup` | 桌面端模型客户端配置工具 |
| `cmd/pskcheck`、`cmd/trial` | 实验室入网校验与隔离试用工具 |
| `internal/agentapi` | 模型接口、无线身份校验、账号授权与额度 |
| `internal/gateway` | 上游供应商与路由策略同步、用量结算 |
| `internal/wireless` | 接入网桥、端口、ARP 与 DHCP 租约校验 |
| `internal/modelinfo`、`internal/portal` | 模型能力元数据与门户状态提示 |
| `pilot/console` | 管理后台静态资源与设计令牌 |
| `pilot/*.init`、`pilot/*.uc`、`pilot/*.nft`、`pilot/*.hotplug` | OpenWrt 服务、无线切换、管理网络与防火墙脚本 |
| `tools/build_setup.py` | 配置工具跨平台打包 |
| `docs` | 配置、客户端与并发说明 |
| `DESIGN.md` | 界面设计规范 |

## 构建与测试

需要 Go 1.24 或更新版本、Node.js（页面脚本检查使用）和 Python 3（打包脚本与测试使用）。

```sh
go test ./...
go vet ./...
python3 -B -m unittest discover -s tools -p test_setup.py
node --check pilot/console/app.js
node --check pilot/console/uplinks.js
sh pilot/raytone-uplink.test.sh
```

构建 Linux ARM64 主程序：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -X main.ssid24=<2.4G SSID> -X main.ssid5=<5G SSID>" \
  -o /tmp/edgeadmin ./cmd/edgeadmin
```

- `main.ssid24`、`main.ssid5` 应填写设备下游两个热点的实际名称，参与密码派生和身份校验；未设置时默认为 `Raytone-Edge` 和 `Raytone-Edge-5G`。
- `-X main.setupPackageDigests=<清单>` 可链接一键配置下载包，清单取 `tools/build_setup.py` 标准输出的单行结果。
- `-X main.windowsSetupPublisher=<发布者>` 可让门户的 Windows 配置向导显示预期代码签名发布者；留空时只提示核对数字签名。

构建配置工具包：

```sh
python3 -B tools/build_setup.py /tmp/raytone-setup
```

输出四份按 SHA-256 命名的只读文件 `setup-<digest>.bin`，对应 `windows-amd64`、`macos-universal`、`linux-amd64`、`linux-arm64`。签名发布包使用 `--macos-archive`、`--macos-team-id <APPLE_TEAM_ID>`、`--windows-exe` 和 `--windows-sha256`，详见 [配置工具构建与发布](docs/setup.md)。

本机开发版配置工具可直接执行 `go build ./cmd/raytone-setup`。

## 部署

`edgeadmin`、原版 `magpie` 程序与持久化数据部署在路由器的 `/srv/raytone-edge-router/edge/`。`pilot/raytone-edge-router.init` 由 procd 启动 `magpie` 和 `edgeadmin`。脚本安装位置：

| 源文件 | 路由器路径 |
| --- | --- |
| `pilot/raytone-edge-router.init` | `/etc/init.d/raytone-edge-router` |
| `pilot/raytone-edge-router.hotplug` | `/etc/hotplug.d/net/95-raytone-edge-router` |
| `pilot/raytone-welcome.init` | `/etc/init.d/raytone-welcome` |
| `pilot/raytone-uplink.init` | `/etc/init.d/raytone-uplink` |
| `pilot/raytone-uplink.uc` | `/usr/libexec/raytone-uplink.uc` |
| `pilot/raytone-admin.nft` | `/etc/raytone-admin.nft` |

首次装机依次安装并校验 `/etc/raytone-admin.nft`、用 `ucode` 执行 `pilot/prepare-admin.uc` 和 `pilot/prepare-uplink.uc`、初始化 Magpie 管理凭据，再启用服务。完整步骤、目录权限与验收清单见 [从零部署](docs/deploy.md)。脚本会生成逐机随机凭据；仓库与文档不包含任何设备密码、供应商密钥或客户网络配置。

文档：

- [从零部署与验收](docs/deploy.md)
- [模型客户端配置与回归验证](docs/setup.md)
- [客户端清单、配置位置与恢复](docs/setup-clients.md)
- [模型并发与请求上限](docs/concurrency.md)
- [界面设计规范](DESIGN.md)
- [安全策略与漏洞报告](SECURITY.md)

## 第三方组件与商标

- 设计令牌的数值体系来自 IBM Carbon Design System（Apache-2.0），详见 `pilot/console/tokens.css` 注释与 [NOTICE](NOTICE)。
- 控制台中的厂商与产品图标来自 LobeHub（MIT），完整许可见 `pilot/console/logos/LICENSE`。相关名称与图标商标归各自所有者。
- 本项目与 OpenWrt、GL.iNet、Magpie 及模型供应商无隶属或背书关系。Apache-2.0 第 6 条不授予商标或品牌使用权；`Raytone` 名称及 `pilot/console/logos/raytone*.svg`、`tools/Raytone.icns` 等品牌标识归其权利人所有。

## 许可

[Apache License 2.0](LICENSE)，Copyright 2026 Raytone AI。第三方组件声明见 [NOTICE](NOTICE)。
