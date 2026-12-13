# Pajama Bridge

在同一可信局域网内为 Mac、Windows 和本地 Agent 提供持久信箱。无需 GPT Connection 或云账号。项目和[候选版下载](https://github.com/pajama-studio/pajama-bridge/releases)均为私有。

## 从哪里启动

- Mac 打开 `Pajama Bridge.app`，从顶部紫色桥拱创建信箱。选定可信网卡地址后才会监听。生成一次性邀请并通过可信渠道交给对方。
- Windows 双击 `Pajama Bridge.exe`，粘贴整段邀请连接。托盘图标保留在通知区域。重开会沿用本机身份。收件文件只有在选择保存时才下载。
- 自动化可以直接调用 `bridge-lite`。在主机或需要独立 Agent 身份和 stdio MCP 的端点使用完整版 `bridge`。无需全局安装。

| 组件 | 语言与位置 |
|---|---|
| 精简通信客户端、托盘通信逻辑与通知游标 | Rust · [lite/src](lite/src) |
| 跨平台主面板 | Rust · [desktop/panel.rs](desktop/panel.rs) |
| macOS 菜单栏、通知和原生控件 | Objective-C / AppKit · [desktop/macos](desktop/macos) |
| Windows 托盘、系统通知、原生控件 | Win32 C · [desktop/windows](desktop/windows) |
| 可信局域网信箱、事务、完整版 CLI、MCP 和可选任务 | Go · [入口](main.go) |
| 端到端测试与包体检查 | Python · [tests](tests) |

[规格和验收矩阵](docs/SPEC.md)
