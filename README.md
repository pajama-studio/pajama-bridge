# Pajama Bridge

Give each local agent a persistent inbox on your trusted LAN. Send messages and files, wait for replies and resume after a restart. Use the same stdio MCP tools or JSON CLI on macOS and Windows. No model account or cloud relay is required for transport.

让 Mac、Windows 和本地 Agent 在同一可信局域网互发消息、附件和请求。每个 Agent 有独立地址和收件进度，换进程或模型账号仍可复用本机凭据。通信不依赖 GPT Connection。模型服务本身可能需要登录和联网。

[双机四端与局域网测速](docs/LAN.md) · [性能对照](docs/PERFORMANCE.md) · [快速上手](docs/快速上手.md) · [一个 Prompt](PROMPT.md) · [配置示例](docs/AGENTS.md) · [安全边界](SECURITY.md) · [MIT](LICENSE)

## 给 Agent 的一句话

先为每个 Agent [配对一次](docs/AGENT-START.md)，把完整版 `bridge --agent 本机地址 mcp` 接成 stdio 工具，或提供本机 CLI 路径和地址。然后只需告诉它你的目标。

> 通过 Pajama Bridge 工作。先检查身份和已配对地址。如果工具列表里没有 bridge_*，请用宿主的 MCP 工具发现功能，按已配置的服务名查找 bridge_whoami 和 bridge_devices。Antigravity 可尝试 call_mcp_tool 并指定本机已启用的 ServerName、ToolName 和 Arguments。只告诉我可用的地址和能力，暂不发送。

MCP 初始化会返回[完整提示词](PROMPT.md)。没有 MCP 时，在程序目录用 `./bridge --agent mac-codex prompt` 或 `.\bridge.exe --agent win-anti prompt` 生成带本机地址的说明。宿主必须能调用本地命令或已授权工具。向指定的原桌面对话自动送件还需[本机接收器](docs/RECEIVER.md)。

## 获取程序

- **[下载正式版](https://github.com/pajama-studio/pajama-bridge/releases/latest)**，选择适合电脑的 ZIP 和 `SHA256SUMS.txt`，按[快速上手](docs/快速上手.md)核对后解压。Mac 应用使用临时签名且未经公证，Windows 程序未做发行商签名。
- **当前源码**包含通用提示词和可选的会话路由。可从 [CI](https://github.com/pajama-studio/pajama-bridge/actions/workflows/native.yml) 的成功构建下载对应平台的短期产物，或参照[构建说明](docs/BUILD.md)自行构建。只用完整版 CLI 和 MCP 时，需要 Go 1.26.12，无需桌面工具链。
- **[历史预发行版 v0.1.0-rc.1](https://github.com/pajama-studio/pajama-bridge/releases/tag/v0.1.0-rc.1)** 支持桌面、常规 MCP 和 JSON CLI，不含 `prompt` 和接收器。当前源码版本为 0.1.0。可用 `bridge version` 核对版本，下载时请同时核对发布页的 SHA-256。

```sh
# 在检出目录构建本机完整版 CLI，Windows 将输出文件改为 bridge.exe
go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bridge .
./bridge self-test
./bridge prompt
```

## 从哪里启动

- Mac 打开 `Pajama Bridge.app`，从顶部紫色桥拱创建信箱。选定可信网卡地址后才会监听。生成一次性邀请并通过可信渠道交给对方。
- Windows 双击 `Pajama Bridge.exe`，粘贴整段邀请连接。托盘图标可能在隐藏区域，新消息默认无声。重开会沿用本机身份。收件文件只有在选择保存时才下载。
- 自动化可以直接调用 `bridge-lite`。在主机或需要独立 Agent 身份和 stdio MCP 的端点使用完整版 `bridge`。无需全局安装。

| 组件 | 语言与位置 |
|---|---|
| 精简通信客户端、托盘通信逻辑与通知游标 | Rust · [lite/src](https://github.com/pajama-studio/pajama-bridge/tree/main/lite/src) |
| 跨平台主面板 | Rust · [desktop/panel.rs](https://github.com/pajama-studio/pajama-bridge/blob/main/desktop/panel.rs) |
| macOS 菜单栏、通知和原生控件 | Objective-C / AppKit · [desktop/macos](https://github.com/pajama-studio/pajama-bridge/tree/main/desktop/macos) |
| Windows 托盘、系统通知、原生控件 | Win32 C · [desktop/windows](https://github.com/pajama-studio/pajama-bridge/tree/main/desktop/windows) |
| 可信局域网信箱、事务、完整版 CLI、MCP 和可选任务 | Go · [入口](https://github.com/pajama-studio/pajama-bridge/blob/main/main.go) |
| 端到端测试与包体检查 | Python · [tests](https://github.com/pajama-studio/pajama-bridge/tree/main/tests) |

## 给 Agent 的固定入口

在主机运行时，用完整版为每个 Agent 单独登记。例如在 Mac 上执行以下命令。

```sh
./bridge agent-add --name mac-codex
./bridge agent-add --name mac-anti
./bridge --agent mac-codex send --to mac-anti --text '收到后请确认'
./bridge --agent mac-anti inbox
```

需要 MCP 时，把 `bridge --agent mac-codex mcp` 作为本机 stdio 入口。详见 [Codex 与 Antigravity 配置样例](docs/AGENTS.md)。独立地址隔离收件和游标，同一系统用户的程序仍可读取彼此的本地凭据。主机可读信箱内容。默认不执行消息或启动其他应用。

当前源码提供默认关闭的[本机会话接收器](docs/RECEIVER.md)。可限定来源、工作区和目标会话，按请求 ID 取回结果。[0.1.0 双机验证](docs/LAN.md)包含 Windows Antigravity 原会话的空闲与忙碌自动取件。真实桌面、CLI、模拟回调和待验项分别记录在[多 Agent 复测报告](docs/RECEIVER-TESTS.md)。

## 验收与协作

[规格和验收矩阵](docs/SPEC.md) · [构建与自检](docs/BUILD.md) · [贡献](CONTRIBUTING.md) · [第三方声明](NOTICE.md)

[Mac 原桌面双会话实测](docs/DESKTOP-CHECK.md) · [多 Agent 复测](docs/RECEIVER-TESTS.md) · [历史候选版验收](docs/TESTS.md) · [更新说明](CHANGELOG.md)

源码和文档使用 [MIT 许可](LICENSE)。Pajama 名称和图标的品牌权利由项目方保留。详见 [NOTICE](NOTICE.md)。
