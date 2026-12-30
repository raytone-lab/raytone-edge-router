# GL-MT6000 从零部署

本指南说明如何在 GL-MT6000（AX6000）上从 OpenWrt 初始化到启动 Raytone Edge Router。仓库不包含 OpenWrt 固件、Magpie CLI 二进制、设备凭据或客户网络配置。

## 1. 前置条件

- 硬件：GL-MT6000（ARM64），管理电脑直连 LAN 5，WAN 接上游网络；普通终端接 LAN 1～4 或下游无线热点。
- 系统：原版 OpenWrt 25.12.x，构建目标 `mediatek/filogic`，并具备 `fw4`/`nftables`、`hostapd`、`iw`、`iwinfo`、`ucode`、`dnsmasq`、`ubus`。官方固件从 <https://downloads.openwrt.org/releases/25.12.6/targets/mediatek/filogic/> 获取，核对 `sha256sums` 后安装 `openwrt-25.12.6-mediatek-filogic-glinet_gl-mt6000-squashfs-sysupgrade.bin`。
- 网关：官方 [Magpie CLI v0.1.6462](https://github.com/yetone/magpie/releases/tag/v0.1.6462) 的 `magpie-cli-linux-arm64`，本仓库不包含该二进制。下载并核对摘要：

```sh
curl -fL https://github.com/yetone/magpie/releases/download/v0.1.6462/magpie-cli-linux-arm64 -o /tmp/magpie-cli-linux-arm64
sha256sum /tmp/magpie-cli-linux-arm64
```

  预期 SHA-256：`f8c3c8a9fd21185ee9696b6ef49577df796cdef1e4b9e9784d724547a81912e9`。

- 构建机：Go 1.24 或更新版本；可选 Python 3（打包配置工具）和 Node.js（页面脚本检查）。
- 网络规划：
  - LAN 5 是唯一的有线管理口（`lan5`），管理网段 `192.168.8.0/24`，路由器地址 `192.168.8.1/24`。
  - 独立管理 Wi-Fi 使用 `192.168.9.0/24`，仅在后台手动开启。
  - 上游网段不得与本机的 `192.168.8.0/24`、`192.168.9.0/24` 重叠。
  - 两个下游用户热点分别由 `radio0`（2.4 GHz，`phy0-ap0`）和 `radio1`（5 GHz，`phy1-ap0`）提供，接入 `lan`，使用 WPA2 个人多密码（PPSK）。对应配置要求：

| 配置段 | 加密 | `wpa_psk_file` |
| --- | --- | --- |
| `wireless.default_radio0` | `psk2` | `/var/run/hostapd-phy0-ap0.psk` |
| `wireless.default_radio1` | `psk2` | `/var/run/hostapd-phy1-ap0.psk` |

  两个热点不设置共享 `key` 或 SAE；密码表由 `edgeadmin` 维护，属主 `network:network`、权限 `0600`。热点的 SSID 要与构建 `edgeadmin` 时的 `main.ssid24`、`main.ssid5` 一致；未设置时默认值是 `Raytone-Edge` 与 `Raytone-Edge-5G`。

## 2. OpenWrt 基础准备

1. 安装官方 OpenWrt 镜像并设置 `root` 密码。首次启动地址为 `192.168.1.1`，通过 LAN 5 登录后确认板型：

```sh
ubus call system board
```

2. 将 LAN 地址改为 `192.168.8.1/24`，时区设为 `Asia/Shanghai`。先运行 `uci show network.lan.ipaddr` 确认 LAN 地址为列表格式（当前固件默认 `192.168.1.1/24`），再执行：

```sh
uci del_list network.lan.ipaddr='192.168.1.1/24'
uci add_list network.lan.ipaddr='192.168.8.1/24'
uci set system.@system[0].zonename='Asia/Shanghai'
uci set system.@system[0].timezone='CST-8'
uci commit network
uci commit system
sync
reboot
```

重启后从 LAN 5 执行 `ssh root@192.168.8.1` 登录，核对 `uci show network.lan.device` 为 `br-lan`，并确认 `radio0`（2.4 GHz）和 `radio1`（5 GHz）的无线配置。

3. 配置 `default_radio0`、`default_radio1` 两个下游热点（或使用设备已有的等价配置），确保上面的 `psk2`、`wpa_psk_file`、SSID 与网络归属满足要求。后续 `prepare-admin.uc` 还会检查：`network.lan.device=br-lan`、`wireless.radio0.band=2g`、`/sys/class/net/lan5/brport/port_no` 存在、`/etc/raytone-admin.nft` 已存在，且没有待提交的 UCI 修改。

## 3. 构建 edgeadmin

在仓库根目录构建 Linux ARM64 主程序。`main.ssid24`、`main.ssid5` 必须与两个下游热点的实际 SSID 一致：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false \
  -ldflags="-s -w -X main.ssid24=<2.4G SSID> -X main.ssid5=<5G SSID>" \
  -o /tmp/edgeadmin ./cmd/edgeadmin
sha256sum /tmp/edgeadmin
```

如需在用户门户提供一键配置下载，先按 [配置工具构建与发布](setup.md) 生成 `setup-<digest>.bin` 包，再把 `tools/build_setup.py` 标准输出的清单追加到 `-ldflags` 的 `-X main.setupPackageDigests=<清单>`。Windows 配置向导的预期发布者通过 `-X main.windowsSetupPublisher=<发布者>` 配置；留空时只提示核对数字签名。

## 4. 首次配置：防火墙、管理网络与上联

管理电脑直连 LAN 5，把仓库 `pilot` 目录中的脚本上传到路由器。先安装并校验防火墙规则：

```sh
scp pilot/raytone-admin.nft root@192.168.8.1:/etc/raytone-admin.nft
scp pilot/prepare-admin.uc pilot/prepare-uplink.uc root@192.168.8.1:/tmp/
ssh root@192.168.8.1 '
chmod 600 /etc/raytone-admin.nft
nft -c -f /etc/raytone-admin.nft
'
```

确认设备为新机，没有待提交的 UCI 修改，也没有已有的 `rtadmin` 防火墙区、网桥或无线接口。执行管理网络初始化，正常输出 `ready`：

```sh
ssh root@192.168.8.1 '
umask 077
ucode -c -o /dev/null /tmp/prepare-admin.uc
ucode /tmp/prepare-admin.uc
'
```

该脚本会创建独立网桥 `br-rtadmin`、`192.168.9.1/24` 管理接口、DHCP、防火墙区域和初始关闭的管理热点，并把管理热点名称和随机密码写入 UCI。随后核对防火墙和配置：

```sh
ssh root@192.168.8.1 '
fw4 check
ubus call network reload
sleep 3
fw4 check
/etc/init.d/firewall reload
/etc/init.d/dnsmasq reload
nft list chain netdev raytone_admin wired
nft list chain inet raytone_guard input
uci -q get wireless.rtadmin.disabled
'
```

`wireless.rtadmin.disabled` 应为 `1`；管理热点在完成 LAN 5 验证并通过后台确认前保持关闭。管理热点名称与密码可在路由器上用 `uci -q get wireless.rtadmin.ssid` 和 `uci -q get wireless.rtadmin.key` 查看，只限管理员本机使用。

仅在新设备首次装机时执行上联初始化，正常输出 `ready`；已有 STA 配置、已有 `raytone_uplink` 配置或已有 `wwan` 的设备会拒绝执行，升级时应跳过：

```sh
ssh root@192.168.8.1 '
umask 077
ucode -c -o /dev/null /tmp/prepare-uplink.uc
ucode /tmp/prepare-uplink.uc
rm -f /tmp/prepare-admin.uc /tmp/prepare-uplink.uc
'
```

该脚本建立空白 `wwan` DHCP 接口并加入现有 WAN 防火墙区，客户后续通过后台的无线中继页面配置上游网络。

## 5. 安装主程序、网关与服务脚本

在路由器建立运行目录和权限。`/srv/raytone-edge-router/edge` 由 `root:root` 管理，`work/` 归 `network:network`，`state/` 归 `nobody:nogroup`：

```sh
ssh root@192.168.8.1 '
mkdir -p /srv/raytone-edge-router/edge
chmod 711 /srv/raytone-edge-router/edge
mkdir -m 700 /srv/raytone-edge-router/edge/work /srv/raytone-edge-router/edge/state
chown network:network /srv/raytone-edge-router/edge/work
chown nobody:nogroup /srv/raytone-edge-router/edge/state
'
```

复制构建产物和脚本，并设置权限：

```sh
scp /tmp/edgeadmin root@192.168.8.1:/srv/raytone-edge-router/edge/edgeadmin
scp /tmp/magpie-cli-linux-arm64 root@192.168.8.1:/srv/raytone-edge-router/edge/magpie
scp pilot/raytone-edge-router.init root@192.168.8.1:/etc/init.d/raytone-edge-router
scp pilot/raytone-welcome.init root@192.168.8.1:/etc/init.d/raytone-welcome
scp pilot/raytone-uplink.init root@192.168.8.1:/etc/init.d/raytone-uplink
scp pilot/raytone-edge-router.hotplug root@192.168.8.1:/etc/hotplug.d/net/95-raytone-edge-router
scp pilot/raytone-uplink.uc root@192.168.8.1:/usr/libexec/raytone-uplink.uc
ssh root@192.168.8.1 '
chmod 755 /srv/raytone-edge-router/edge/edgeadmin /srv/raytone-edge-router/edge/magpie \
  /etc/init.d/raytone-edge-router /etc/init.d/raytone-welcome /etc/init.d/raytone-uplink \
  /etc/hotplug.d/net/95-raytone-edge-router
chmod 600 /usr/libexec/raytone-uplink.uc
'
```

安装位置汇总：

| 源文件 | 路由器路径 | 权限 |
| --- | --- | --- |
| `pilot/raytone-edge-router.init` | `/etc/init.d/raytone-edge-router` | `0755` |
| `pilot/raytone-welcome.init` | `/etc/init.d/raytone-welcome` | `0755` |
| `pilot/raytone-uplink.init` | `/etc/init.d/raytone-uplink` | `0755` |
| `pilot/raytone-edge-router.hotplug` | `/etc/hotplug.d/net/95-raytone-edge-router` | `0755` |
| `pilot/raytone-uplink.uc` | `/usr/libexec/raytone-uplink.uc` | `0600` |
| `pilot/raytone-admin.nft` | `/etc/raytone-admin.nft` | `0600` |

如果构建时链接了配置工具包，把四份 `setup-<digest>.bin` 放到 `edgeadmin` 同一目录，并保持只读：

```sh
scp /tmp/raytone-setup/setup-*.bin root@192.168.8.1:/srv/raytone-edge-router/edge/
ssh root@192.168.8.1 'chmod 444 /srv/raytone-edge-router/edge/setup-*.bin'
```

## 6. 初始化 Magpie 管理凭据

`edgeadmin` 启动时从受限文件 `work/admin` 读取 Magpie 管理 Key；缺失或内容不足会以状态 3 退出。在启动服务前，以 Magpie 的运行用户身份生成 Key，并配置其管理权限与本地隧道：

```sh
ssh root@192.168.8.1
cd /srv/raytone-edge-router/edge
umask 077
export HOME=$PWD/state XDG_DATA_HOME=$PWD/state/data XDG_CONFIG_HOME=$PWD/state/config
export XDG_STATE_HOME=$PWD/state/log XDG_CACHE_HOME=$PWD/state/cache TMPDIR=$PWD/state
export MAGPIE_ADDR=127.0.0.1:3425 MAGPIE_NO_ACCOUNTS=1 MAGPIE_NO_KEYCHAIN=1
export MAGPIE_UPDATE_FEED=http://127.0.0.1:1/disabled
mg() { start-stop-daemon -S -c nobody:nogroup -d "$PWD/state" -x "$PWD/magpie" -- "$@"; }
mg gateway-key add edgeadmin > work/admin
test -s work/admin
chmod 600 work/admin
chown network:network work/admin
id=$(mg gateway-key list | awk '/edgeadmin/{print $1}')
test -n "$id"
mg gateway-key admin "$id" local >/dev/null
mg lan tunnels on >/dev/null
exit
```

## 7. 启用并启动服务

```sh
ssh root@192.168.8.1 '
/etc/init.d/raytone-uplink enable
/etc/init.d/raytone-welcome enable
/etc/init.d/raytone-edge-router enable
/etc/init.d/raytone-edge-router start
/etc/init.d/raytone-welcome start
/etc/init.d/raytone-uplink start
'
```

`edgeadmin` 首次启动会在 `work/` 中创建 `edge.db` 和 `edge.db.key`，并监听管理、门户与提示端口。重启后应能由 procd 自动拉起全部服务。

## 8. 验收

在路由器上检查服务、监听端口、权限、载波和资源：

```sh
fw4 check
nft list chain netdev raytone_admin wired
nft list chain inet raytone_guard input
uci -q get wireless.rtadmin.disabled
cat /sys/class/net/lan5/carrier
cat /sys/class/net/phy0-ap0/carrier /sys/class/net/phy1-ap0/carrier
/etc/init.d/raytone-edge-router enabled
/etc/init.d/raytone-edge-router status
/etc/init.d/raytone-welcome enabled
/etc/init.d/raytone-welcome status
/etc/init.d/raytone-uplink enabled
/etc/init.d/raytone-uplink status
netstat -lnt | grep -E ':(18882|18885|18886|3425) '
netstat -lnu | grep ':18887 '
sha256sum /srv/raytone-edge-router/edge/edgeadmin /proc/$(pidof edgeadmin)/exe /srv/raytone-edge-router/edge/magpie
df -h /overlay
grep MemAvailable /proc/meminfo
```

预期结果：

- `18882` 只在 `192.168.8.1` 和 `192.168.9.1` 监听；`18885` 只在 `192.168.8.1` 监听；提示端口 `18886/TCP`、`18887/UDP` 位于管理/用户局域网；`3425` 只监听回环地址。
- `phy0-ap0` 与 `phy1-ap0` 载波为 `1`；启用管理热点后 `rtadmin0` 载波为 `1`，并加入 `br-rtadmin`。
- `work/admin` 属主 `network:network`、权限 `0600`；`work/` 与 `state/` 权限 `0700`；`work/edge.db*` 权限 `0600`；两张 `hostapd-*.psk` 密码表属主 `network:network`、权限 `0600`。

在管理电脑验证页面与访问边界：

1. 直连 LAN 5，打开 <http://192.168.8.1:18882/>，使用 OpenWrt `root` 管理员密码登录，确认设备、上游与账号页面可用。
2. 在后台确认有线管理正常后，再开启「管理 Wi-Fi」；用路由器上的 `uci -q get wireless.rtadmin.ssid` 和 `uci -q get wireless.rtadmin.key` 获取管理热点名称和密码。连接后打开 <http://192.168.9.1:18882/>；管理无线不应提供 SSH、模型接口或跨网转发。
3. 创建至少一个无线账号，分配模型和每日额度后，用该账号的个人密码连接两个用户热点；打开 <http://192.168.8.1:18885/>，并验证 `http://192.168.8.1:18885/v1/models`。模型调用验证见 [客户端配置](setup.md)。
4. 从普通用户热点、LAN 1～4 和 WAN 尝试访问管理后台、LuCI 和 SSH，均应不可达。

详细客户端配置、备份恢复与回归验证见 [配置工具、客户端与恢复](setup.md) 和 [客户端清单](setup-clients.md)。

## 9. 升级、备份与恢复

- 更新 `edgeadmin` 时确认没有在途或待核算的模型请求；用相同的 `ssid24`、`ssid5` 和 `setupPackageDigests` 重新构建，核对 SHA-256 后先放到路由器同文件系统的暂存目录，再以重命名原子替换 `/srv/raytone-edge-router/edge/edgeadmin`，保留上一版用于回滚。同步更新启动脚本或热插拔脚本时先核对文件内容，再 `/etc/init.d/raytone-edge-router restart`。
- 保留 `work/edge.db.key` 与数据库快照配套使用；不要混用不同时间点的 `work/edge.db`、`edge.db.key`、WAL 文件和 `state/`。替换程序后检查 `work/edge.db*` 权限仍为 `0600`。
- 完整备份/迁移需在维护窗口依次停止 `raytone-uplink`、`raytone-welcome`、`raytone-edge-router`，确认监听端口释放后归档 `/srv/raytone-edge-router/edge`（跳过运行时 `work/control.sock`）以及 `/etc/init.d/raytone-edge-router`、`/etc/init.d/raytone-welcome`、`/etc/init.d/raytone-uplink`、`/usr/libexec/raytone-uplink.uc`、`/etc/config/raytone_uplink`、`/etc/config/wireless`、`/etc/raytone-admin.nft`、`/etc/hotplug.d/net/95-raytone-edge-router`。归档包含私钥、密钥和管理凭据，只能存放在受限本地位置，禁止提交到仓库。
- 恢复时先确认目标设备固件、目录结构和程序版本兼容，成对恢复 `work/edge.db`、`work/edge.db.key`、WAL、`state/` 与配置文件，复核属主权限和程序摘要后按顺序启用服务并重新验收。

## 10. 常见问题

| 现象 | 检查 |
| --- | --- |
| `prepare-admin.uc` 不输出 `ready` | 检查是否有未提交的 UCI 修改、`br-lan` 与 `192.168.8.1` 配置、`radio0` 是否 `2g`、`lan5` 桥端口是否存在、`/etc/raytone-admin.nft` 是否存在、是否已有 `rtadmin` 网桥/防火墙区/无线接口 |
| `prepare-uplink.uc` 被拒绝 | 设备已有 STA 无线接口、已有 `raytone_uplink` 优先级或已有 `wwan` 配置；已装机设备不要重复执行 |
| `edgeadmin` 未启动 | 检查 `work/admin` 是否存在且属主/权限正确（缺失时进程以状态 3 退出）；检查 `work/edge.db.key` 权限和数据库状态；查看服务状态和日志 |
| 管理页面可登录但模型请求失败 | 核对账号密码、无线归属、账号的 `wireless`/`synced` 状态、供应商模型授权，以及 `work/edge.db*` 与 `state/` 是否完整 |
| 用户无线密码不生效 | 检查两个用户热点的 `wpa_psk_file` 路径、属主 `network:network` 与权限 `0600`，并确认 `hostapd` 正常运行且热点载波为 `1` |