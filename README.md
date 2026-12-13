# Pajama Bridge

在同一可信局域网内为 Mac、Windows 和本地 Agent 提供持久信箱。无需 GPT Connection 或云账号。项目和[候选版下载](https://github.com/pajama-studio/pajama-bridge/releases)均为私有。

[中文入门](docs/快速上手.md) · [Agent 接入](docs/AGENTS.md) · [本版更新](CHANGELOG.md) · [测试报告](docs/TESTS.md) · [安全与卸载](SECURITY.md)

## 让任意 Agent 上手

把 [PROMPT.md](PROMPT.md) 交给支持 MCP 或本地命令的 Agent 即可了解收发规则。先为它配好独立地址。开发分支的完整版可用 `bridge --agent mac-codex prompt` 生成带本机身份的说明。stdio MCP 初始化也会返回同一份说明。无需让 Agent 读取整个仓库。

[新手接入](docs/AGENT-START.md) · [四个地址与双向示例](docs/AGENTS.md) · [Mac 桌面双会话实测](docs/DESKTOP-CHECK.md) · [会话授权与撤销](docs/RECEIVER.md)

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

开发分支提供默认关闭的[本机会话接收器](docs/RECEIVER.md)。可限定来源、工作区和目标会话，按请求 ID 取回结果。已发布的候选包仍使用原来的接口。真实桌面、CLI、模拟回调和待验项分别记录在[多 Agent 复测报告](docs/RECEIVER-TESTS.md)。

## 验收与协作

[规格和验收矩阵](docs/SPEC.md) · [构建与自检](docs/BUILD.md) · [贡献](CONTRIBUTING.md) · [第三方声明](NOTICE.md)

目前为私有候选版，尚未授予公众开源许可。最新包使用本地构建，平台验证范围见[报告](docs/TESTS.md)。
