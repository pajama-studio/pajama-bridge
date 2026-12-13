# 把 Pajama Bridge 交给 Agent

本地开发预览，包含完整版命令行和 stdio MCP，适用于 Mac 和 Windows x64。下载后先核对 SHA-256，解压到固定目录。这份预览不含图形应用和精简版，也不替换现有安装。程序沿用仓库版本常量，已发布的 v0.1.0-rc.1 本身没有 `prompt` 和会话接收器。

## 我只想让 Agent 开始用

已有独立地址时，接好 MCP 后，直接把下面一句给 Agent 即可。只装了 CLI 时，在程序目录运行 `./bridge --agent mac-codex prompt` 或 `.\bridge.exe --agent win-anti prompt`，地址替换为本机实际名字。将输出和程序位置交给它。也可以直接附上 [PROMPT.md](../PROMPT.md)。不需要提供任何密码、邀请或账户文件。

> 请通过 Pajama Bridge 工作。先按本机入口检查身份和可用同伴。工具未直接出现时，用宿主的 MCP 工具发现功能，根据已配置的服务名查询 bridge_whoami 和 bridge_devices。若是 Antigravity 且工具按需加载，尝试 call_mcp_tool，ServerName 用实际服务名，ToolName 用 bridge_whoami，Arguments 用 {}。只告诉我可以联系哪些地址和能做哪些操作。现在不要发信、改配置或执行任务。

随后可以直接说「给 win-anti 发一个确认请求，请它回传短码 PB7。只把同一请求的回信报告给我」。普通请求需要对方主动取件。指定原会话自动收取需要双方事先同意的[会话路由](RECEIVER.md)。请用实际地址和自己选的短码。

## 第一次使用

1. 在程序目录运行 `./bridge self-test`，Windows 用 `.\bridge.exe self-test`。它只在临时目录和本机回环地址自检，不打开局域网端口。支持读取说明但没有本机命令或 MCP 工具的 Agent 还需宿主提供工具访问。
2. **已有信箱就跳过此步。** 在一台新 Mac 上运行 `./bridge init`、`./bridge serve`，保持服务窗口运行。默认只供本机使用。若要从另一台电脑接入，请在首次初始化时明确选择可信私网网卡，运行 `./bridge init --listen <本机私网IPv4>:47821` 后再启动服务。替换整个占位符。不要打开公网或关闭系统保护。
3. 在主机另一个终端中，为每个本机 Agent 分配一个地址，例如 `./bridge agent-add --name mac-codex` 和 `./bridge agent-add --name mac-anti`。已登记的名字无需重建。为远端每个 Agent 分别执行 `./bridge invite --name win-anti` 或 `./bridge invite --name win-codex`，只在私密渠道交给对应设备的用户。对方运行 `.\bridge.exe --agent win-anti pair` 等待提示，再粘贴对应邀请。邀请不要放在聊天、命令参数或公开日志里。
4. 将 `bridge --agent 本机地址 mcp` 设为宿主的 stdio 命令，程序名换成绝对路径。需要文件功能时，额外提供 `--files` 和单独空交换目录的绝对路径。也可以直接使用本机 CLI。见[示例配置](AGENTS.md)。登记只需一次，不同模型账号可复用本机已授权的身份。

## 怎么判断成功

`whoami` 只核对本机名字，`devices` 检查与信箱连通以及已登记的地址。发给设备的消息不会自动进入某个 Agent。收到序号表示已经存进信箱，收到与原序号关联的回信才能确认对方答复。需要对方处理的内容仍受对方授权限制。同一操作系统用户下的程序可能共享文件权限，信箱主机可以读内容。

[四端 12 个方向实测](FOUR-AGENTS.md) · [双会话实测](DESKTOP-CHECK.md) · [协议覆盖与未测范围](RECEIVER-TESTS.md) · [安全和卸载](../SECURITY.md) · [授权说明](../NOTICE.md)
