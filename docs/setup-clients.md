# 客户端覆盖和恢复

[下载和使用方法](setup.md)

配置工具在当前用户的 PATH、配置目录、应用数据目录和编辑器扩展目录中查找安装痕迹。未运行过的 GUI、便携版和自定义安装位置可能无法识别。自动配置的范围以程序预览为准。配置成功表示文件已经写入，实际模型可用性还取决于客户端版本和账号权限。

## 可自动配置的 12 个客户端

| 客户端 | 配置方式 |
| --- | --- |
| OpenCode | 合并 `~/.config/opencode/opencode.json` 中的 `provider.raytone`。已有 JSONC 文件时跳过并提示手动合并 |
| OpenClaw | 合并 `~/.openclaw/openclaw.json` 中的 `models.providers.raytone`。保留并补充已有的模型白名单 |
| Pi、OMP | 分别合并 `~/.pi/agent/models.json` 和 `~/.omp/agent/models.json` 中的 `providers.raytone` |
| Continue | 在 `~/.continue/config.yaml` 或已有的 `config.json` 中添加 Raytone 模型 |
| Crush | 在用户配置或应用数据目录的 `crush.json` 中合并独立提供商 |
| Codex | 在 `CODEX_HOME` 或 `~/.codex` 下写入 `raytone-edge.config.toml` 和 `raytone-edge.models.json`。专用启动器 `raytone-codex` 提供完整授权模型菜单。普通命令的切换方法见下文 |
| Claude Code | 在 `CLAUDE_CONFIG_DIR` 或 `~/.claude` 下生成 `raytone-edge/settings.json`。运行 `raytone-claude` 使用独立配置，保留默认登录状态 |
| Aider、Qwen Code、Hermes Agent、Goose | 分别运行 `raytone-aider`、`raytone-qwen`、`raytone-hermes`、`raytone-goose`，只在启动的进程中设置模型和地址 |

专用启动器位于 `~/.config/raytone-edge/bin/`，Windows 文件名带 `.cmd`。设置了 `XDG_CONFIG_HOME` 时，以程序显示的实际路径为准。配置工具不会修改全局 PATH。启动器从同一配置根目录下的 `api-key` 文件读取个人密码。单模型客户端默认使用授权列表中的第一个模型。已有同名且指向其他地址的配置会被保留。

## Codex 的默认模型和原供应商

macOS 和 Linux 用户在预览页的「Codex 默认模型」下拉框中选择路由器模型，Windows 用户首次配置时按提示输入模型 ID。首次选择「保留当前默认设置」或在 Windows 直接回车，普通 `codex` 仍使用原供应商。若已切换到路由器，重新运行向导会更新模型和参数。当前默认模型仍有权限时会保留，否则使用授权列表第一项。确认写入后请新开 Codex 会话。需要支持独立配置文件、命令认证和本地模型目录的 CLI，已在 Windows Codex CLI 0.179.0 验证。

已经使用一键配置并保存个人凭据后，可以只调整 Codex。下面的 PowerShell 命令以 `glm-5.4` 为例，请替换为账号有权使用的模型。若未指定 ID，首次切换会采用授权列表第一项。重新运行会保留仍有权限的默认模型。

~~~powershell
.\raytone-setup-windows.exe --codex-default glm-5.4
~~~

已经切换过的用户可用下载页的最新版工具重新拉取模型和参数。执行以下命令后确认预览，输入 `y`，再新开一个 Codex 会话。工具使用已保存的个人凭据，保留仍有权限的当前模型。若文件名带有编号，请使用实际文件名。

~~~powershell
.\raytone-setup-windows.exe --codex-default
~~~

- 目录按授权路由同步上游返回的上下文窗口和可选思考等级。模型说明中的窗口单位为 Token，选择模型后可查看其思考等级。如果上游只标明支持推理，未列出具体等级，工具会将选项留空。刷新后，已撤回的参数不会沿用。同名模型只取当前授权路由的参数，原模型从原目录快照读取。管理端无需另行设置。
- 重新启动普通 `codex`，在 `/model` 菜单中，`Raytone Wi-Fi` 表示路由器模型。授权列表由路由器返回，上游服务可能暂时无法提供其中某个模型。更换模型前请确认名称和来源。
- 标为 `Original | codex -p original` 的条目供查阅。`/model` 只切换模型，同一会话继续使用原先启动时的供应商。在路由器会话直接选原模型仍会把请求发送给路由器。使用原供应商时，请在新终端运行 `codex -p original` 再选模型。同名 ID 在合并菜单中只显示一次，原供应商的同名模型仍在原配置中。
- 首次切换时读取显式模型目录或本机 `models_cache.json`，将原目录快照保存到 `raytone-original.models.json`，用 `original.config.toml` 引用原供应商和快照。隐藏模型不加入合并菜单。快照不会随账号权限自动更新。缺少原目录时先运行普通 `codex` 并打开 `/model`。已有同名文件冲突时保留用户文件。
- 工具备份修改前的 `config.toml`，保留其他供应商与登录文件。默认供应商从个人目录的 `api-key` 读取凭据。恢复含 Codex 文件的批次时先校验整批，如果文件已有后续编辑或备份校验失败，工具停止恢复，保留现有配置依赖的文件。

## 仅检测并提供提示的 9 个客户端

- Cline、Roo Code、Kilo Code、Jan、Cherry Studio、Chatbox 需要在客户端内选择本地直连的 OpenAI 兼容服务。请按照配置工具列出的地址和授权模型 ID 操作。
- Cursor、Windsurf、GitHub Copilot 的云端服务无法直接访问这台局域网路由器。请勿向这些云端服务提交个人 Wi-Fi 密码。

配置工具不会修改这些应用的私有数据库、系统密钥链或扩展存储。

## 备份和恢复

写入前会核对文件自预览后是否发生变化，拒绝通过符号链接写入。每个文件单独备份并原子替换，单项失败可能留下其他已成功的更改。macOS 和 Linux 上配置文件、凭据和备份使用 `0600` 权限，启动器使用 `0700`。Windows 依赖当前用户目录的访问控制。

macOS 和 Linux 用户重新打开配置程序，在首页选择「恢复本机备份」，按本地时间选择备份，再点击「查看恢复内容」。核对将还原或移除的文件，选择「确认恢复」。可离线恢复同一用户以前用脚本生成的兼容备份。若要撤销多次更改，请从最新一批开始。

Windows 在写入后会显示备份目录和恢复命令。保留配置程序，在 PowerShell 中执行该命令。示例中的路径应替换为实际文件和备份目录。

~~~powershell
& 'C:\Users\me\Downloads\raytone-setup-windows.exe' --restore 'C:\Users\me\.config\raytone-edge\backups\RUN'
~~~

高级用户可向可执行文件传入 `--cli` 使用交互式终端，或传入 `--restore 备份目录` 直接恢复。Linux 的可执行文件为 `Raytone-Setup`，macOS 的可执行文件位于 `Raytone Setup.app/Contents/MacOS/Raytone-Setup`。

恢复只处理备份清单内允许的目标。原文件会恢复，配置工具新建的文件会移除。图形向导在预览和确认时分别校验整批文件，若有后续编辑或备份校验失败，会停止并提示。
