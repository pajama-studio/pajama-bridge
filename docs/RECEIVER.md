# 把请求送到指定的本机会话

**默认关闭。普通 MCP 与 JSON CLI 双机收发见[四端实测](reports/FOUR-AGENTS.md)。** 两端都使用 0.1.0 完整版 `bridge`。先读[验证范围](reports/RECEIVER-TESTS.md)和[验收矩阵](reports/MULTI-AGENT-ACCEPTANCE.md)。历史候选版 v0.1.0-rc.1 未包含这组命令。使用时保留原来的 Codex Connection 即可。Bridge 跨设备只走已经配对的 TLS 信箱。各产品沿用目标机器当前用户的登录、审批、模型和计费设置。

| 你需要的投递方式 | 本地授权 | 确认依据 |
|---|---|---|
| 给 Antigravity App 原主会话 | `--provider antigravity --desktop --session UUID` | Sidecar 定向发送取件通知，原主会话的工具调用和前后 Hook 都匹配。[Mac](reports/DESKTOP-CHECK.md) 与 [Windows](reports/LAN.md) 均实测空闲和忙碌，测试版本不同。忙碌时可能延后处理 |
| 继续 Codex 本地线程 | `--provider codex --session UUID` | 本机 app-server 返回匹配线程、工作区和新回合，收到同一回合的结束事件。桌面窗口是否刷新另验 |
| 继续 Antigravity CLI | `--provider antigravity --session UUID` | 本地 `agy acp` 能力协商、CLI 列表与工作区、指定 ID 的 load 和 prompt 应答。未接真实 agy |
| 独立本地任务 | CLI 模式 `--session new` | 明确新建，返回 `independent_task`，不会替代无法续接的目标 |
| 仅待取 | `--session manual` | 保存在 Bridge，回 `pending_manual`。不启动产品或调用模型 |

## 1　先在收件机明确允许什么

在可信私网按[快速上手](快速上手.md)和[一次登记](AGENTS.md)准备信箱。在主机创建 `mac-codex`。远端用各自的一次性邀请配对 `win-codex` 和 `win-anti`。名称在同一信箱内唯一，每个地址对应一套凭据。两台电脑可登录不同账号。一次配对后换进程或模型账号可以复用同一系统用户下的 Bridge 数据。不要共用不同接收模式的地址。

在仓库根目录用 Go 1.26.12 运行 `go build -trimpath -o bridge .`，Windows 输出文件改成 `bridge.exe`。放在用户控制的固定位置。用下面的只读发现选定路径，`probe` 仅在本机用户确认文件可信后运行。示例路径、工作区和 UUID 都需要替换。

```sh
./bridge discover
./bridge discover --provider antigravity --app /Applications/Antigravity.app
./bridge probe --provider antigravity --desktop --cli "$HOME/.gemini/antigravity/bin/agentapi"
./bridge probe --provider codex --cli /absolute/path/to/codex
./bridge probe --provider antigravity --cli /absolute/path/to/agy
```

发现会查看 PATH、常见安装目录、macOS Spotlight 或 Windows App Paths，并列出当前用户或登录会话下匹配的应用进程。`cli_paths`、`sidecar_paths`、`app_paths` 分开显示。Windows 选择原生 exe，不能指定 cmd、批处理或 PowerShell 启动器。`--cli` 和 `--app` 可指定绝对路径。有多个 CLI 时必须选定一个。应用运行和 CLI 能用是两件事。`probe` 在临时用户目录读取命令帮助、版本或生成的接口描述，不发送测试任务。无法识别的版本应先在隔离环境验证。

### Antigravity 已经打开的桌面对话

仅在独立测试用户、测试工作区和两个无敏感内容的测试主会话中启用。通过本地可信的 [Hooks](https://antigravity.google/docs/hooks/) 事件或产品提供的会话信息核实目标 `conversationId`、相同的 `rootConversationId` 和单一 `workspacePaths`。不确定 ID 时先用 `manual`。不扫描聊天记录，不根据前台窗口、项目名或最近会话猜测。

在收件机登记，以下为 Windows PowerShell 示例。`--share-output` 只适合允许回传简短结果的测试。去掉它仍返回状态，省略摘要。

```powershell
$bridge = 'C:\Tools\PajamaBridge\bridge.exe'
$api = "$HOME\.gemini\antigravity\bin\agentapi.bat"
& $bridge probe --provider antigravity --desktop --cli $api
& $bridge --agent win-anti route-add --name review --from mac-codex --provider antigravity --desktop --cli $api --workspace 'C:\BridgeLab' --session '11111111-1111-4111-8111-111111111111' --timeout 300 --share-output --confirm-local-route
& $bridge --agent win-anti route-show --name review
```

若安装的是独立的 `agentapi.exe`，将示例换成该程序的绝对路径。Windows 的标准双行 `agentapi.bat` 仅用于解析固定目标。Bridge 直接调用登记并记录摘要的 `language_server.exe agentapi`，不会把票据交给批处理解释器。应用更新后如摘要变化，核实安装来源再重新登记。

需要在 App 内手动启用三项组件。只合并相关键，保留用户原有设置，先备份。示例全部指向同一地址、同一固定程序、同一系统用户。Mac 把 JSON 中的 Windows 程序路径换成实际绝对路径，例如 `/opt/pajama-bridge/bridge`。Hook 的 command 是命令字符串，选用不含空格或特殊字符的固定安全路径。若设置了隔离的 `PAJAMA_BRIDGE_HOME`，所有组件都必须看到相同的值。也可在每条命令的 `--agent` 之前加入 `--home 绝对目录`，仅影响本次运行。

1. [桌面 MCP](examples/antigravity/mcp-fragment.json) 合并到 `~/.gemini/config/mcp_config.json`。按 [MCP 工具配置](https://antigravity.google/docs/mcp/) 对两个工具分别启用 eager。保留服务名 `pajama_bridge`，若该名字已用于普通收发，先单独规划地址和服务器名称，勿覆盖。
2. [工具回调](examples/antigravity/hooks-fragment.json) 合并到**专用测试工作区**的 `.agents/hooks.json`，核对 PreToolUse 和 PostToolUse 已加载。不要把身份文件、允许清单或用户专属路径提交到项目。要求 App 提供顶层会话字段，旧版缺字段时不放行。
3. 依照 [Sidecars 文档](https://antigravity.google/docs/sidecars/#agentapi) 将 [sidecar.json](examples/antigravity/sidecar.json) 放到 `~/.gemini/config/sidecars/pajama-bridge/sidecar.json`，最后把[启用项](examples/antigravity/config-fragment.json) 合并到 `~/.gemini/config/config.json`。由 App 启动 `bridge --agent win-anti receiver --enable-routes --sidecar` 并提供 agentapi。不要在普通终端伪造其环境。

**首次授权**　App 在工具调用前可能询问是否允许。分别核对 `pajama_bridge/bridge_take` 和 `pajama_bridge/bridge_finish`。可以只允许本次，也可只允许指定测试对话后续使用。不要授予所有对话全局权限。第一次等待确认可能超时，过期后不要重用票据。先检查原请求、目标和执行状态。

**一次取件的验证流程**

Sidecar 核对本机授权与已固定的文件摘要，调用 `get-conversation-metadata` 检查命令是否成功，再以参数数组调用 `send-message <UUID> <通知>`。使用普通 Agent 消息，不用 `--as-user`，不创建新对话。通知只有固定说明和随机取件票据。命令返回成功仅记 `submitted`，不据此断言对话已读或已唤醒。

- 目标主会话调用 `bridge_take`，只给 `ticket`。PreToolUse 需核对 App 的会话目录、主会话和工作区，注入最长 120 秒且不超过请求期限的单次证明。照常走本机审批。MCP 再检查地址、授权和存活的接收器，通过后才给出正文、来源、`seq` 和新票据。成功的同一调用 PostToolUse 触发 `accepted`。
- 结果用 `bridge_finish` 交回，带新 `ticket`、原整数 `seq`、`status`（`completed`、`failed` 或 `denied`）和非空 `summary`（最多 4096 个 UTF-8 字节）。只回传准许披露的结果。第二组前后回调匹配后才发最终回信。票据、证明和原始回调不要贴到外部日志。
- 若没有自动开始处理，用户可在**原主会话**显式要求它处理仍有效的取件通知。超时、缺少回调、子会话、另一主会话、IDE 及 CLI 均不算原会话确认。此时在 Bridge 查看历史再核对。CLI [导入桌面会话](https://antigravity.google/docs/cli/commands/resume/) 产生的副本也不算。

### Codex 或 Antigravity CLI

每条本机授权限定一个来源、别名和工作区。只用经过审查的测试目录。示例将新建独立任务。如要续接，在授权时就把 `new` 改为确切的本机线程 UUID。

```sh
./bridge --agent win-codex route-add --name review --from mac-codex \
  --provider codex --cli /absolute/path/to/codex --workspace /absolute/path/to/lab \
  --session new --timeout 120 --share-output --confirm-local-route
./bridge --agent win-codex receiver --enable-routes
```

- [Codex app-server](https://developers.openai.com/codex/app-server/) 通过本机 stdio 启动，按 `account/read`、`thread/read`、`thread/resume` 或 `thread/start` 和 `turn/start` 工作。指定只读沙箱，拒绝向接收器请求的额外授权。已知忙碌状态会等待。独立 app-server 未必能看到其他进程的实时状态。不要多个接收地址或人工同时操纵一个线程。不依赖实验性队列、窗口输入或 CLI 退出码。
- [Antigravity ACP](https://antigravity.google/docs/ide/extensions/acp/) 只接 CLI 范围，使用 `agy acp --sandbox`，依赖 [session/list](https://agentclientprotocol.com/protocol/v1/session-list) 等协商能力。会话列表的路径或目标不符时不调用 prompt，不把导入历史当续谈。IDE 暂无本实现已验证的定向入口。没有适用接口时可用 `manual` 或让目标会话主动运行[常规收件 MCP](AGENTS.md)。
- [Codex Hooks](https://developers.openai.com/codex/hooks/) 和 [MCP](https://developers.openai.com/codex/mcp/) 可在产品运行时配合工具调用。单独配置这两项不会让退出的应用收到请求。本实现没有向正在运行的 Codex GUI 注入内容。

## 2　发送与原路取回

```sh
./bridge --agent mac-codex dispatch --source studio --to win-anti --route review \
  --id run-41 --text '测试数据 PB-41，请只回传此短码和原请求序号'
./bridge --agent mac-codex dispatch --source studio --to win-codex --route review \
  --id run-42 --text '测试数据 PB-42，请只回传此短码'
./bridge --agent mac-codex collect --source studio --id run-42 --timeout 15
./bridge --agent mac-codex collect --source studio --id run-41 --timeout 15
```

`--source` 使用发件主会话唯一的稳定标识，可用实际线程 UUID。CLI 支持 `--text -` 从标准输入读取。每个发件地址的请求 ID 唯一，重试须完全相同，避免使用系统回信前缀 `delivery-`。`dispatch` 先在本机记录来源、目标和内容摘要，信箱返回序号后再补齐映射。`collect` 校验本地来源、回信 ID、信封双方、原序号和原请求 ID，不能靠到达次序配对。CLI 最长等待 120 秒。反向通信在另一端单独授权反向路由，两端无需共享账号。文件走原有 [send-file/get](AGENTS.md) 流程，附件不会自动执行或交给模型。

面向一个发件会话的 [stdio MCP](https://developers.openai.com/codex/mcp/) 示例，务必为不同会话各自指定独立入口或隔离配置，不能让所有会话共用示例别名。

```toml
[mcp_servers.pajama_requests]
command = "/opt/pajama-bridge/bridge"
args = ["--agent", "mac-codex", "mcp", "--source", "studio"]
tool_timeout_sec = 35
```

只提供 `bridge_dispatch {"id":"run-41","to":"win-anti","route":"review","text":"PB-41"}` 与 `bridge_collect {"id":"run-41","timeout":15}`，最长等待 20 秒。重启后同一来源再取即可。**回信由原会话主动领取**。这个来源是本地映射，不会向已关闭的聊天自动插入消息，也不独立证明调用者就是那个 GUI 会话。不同程序若能读取同一系统用户的凭据，就能改用原始历史接口。需要强隔离时用不同系统用户和独立配对身份。

## 3　常驻、离线和撤销

- `receiver --enable-routes` 作为普通用户的常驻进程运行，每个地址串行处理。`--once` 只扫当前积压。用户可在 Mac 自行配置登录用户 LaunchAgent 的 ProgramArguments，或在 Windows 登录启动文件夹放置含固定参数的快捷方式。勿以系统服务、管理员或其他账号运行。本项目不写启动项。
- App 关闭后用户可手动启动。若确实允许自动启动，在登记桌面路由时额外给出 `--app` 指向 `Antigravity.app` 或 `Antigravity.exe`，并另行运行 `bridge --agent win-anti wake --enable-app-launch`。它仅对已授权新请求尝试启动固定应用，不带消息参数，随后由 App 加载 Sidecar。`wake` 不处理任务或签收。启动失败或未加载时保留待取，手动打开应用核对。CLI 路由直接使用选定的官方程序，无需 GUI。
- 电脑睡眠、系统已注销或接收器退出时，在线信箱保存记录。信箱本身不可达时 `dispatch` 显式报错，恢复后用原文和原 ID 重试。它没有持久保存发件正文。接收器联网失败退避，已落盘的回信优先补送。不会回退到 Connection。产品未登录、登录过期或缺少本机审批时，用户需在原端自行处理。
- `pending` 表示还没收到终态，`pending_manual` 表示需要人工处理，`denied` 表示拒绝。`timeout`、`uncertain` 或 `failed` 时先核对本地历史和目标运行状态。`events` 随最终回信返回，各阶段并非实时推送。`session_ref`、`run_ref` 是摘要。Codex 使用线程和回合标识，ACP 使用会话和本次 RPC 关联，桌面用会话和单次票据关联。时间来自不同机器，按事件顺序看。
- `receiver.db` 先记认领再调用外部程序，进程被杀且没有确定结果时回 `uncertain`，不会自动重做。`outgoing.db` 存发件映射，`pickup.db` 存短期取件状态，`wake.db` 有独立游标。不要单独删除数据库或把旧快照当新状态。终态不会随重试自动改变。重新提交前先排除副作用。
- 用 `bridge --agent win-anti route-remove --name review` 撤销绑定。已取走的内容和已经启动的工作不能追溯撤回。程序更新后需重新核对路径和摘要再登记，新授权不处理授权之前的旧请求。彻底退出时停接收器和唤起程序，禁用 Sidecar，移除自加的 MCP、Hook、登录项，再按[卸载说明](SECURITY.md)处理。
- 信箱主机能读取正文。允许的来源可把任意文本发给指定 Agent，可能触发工具、数据披露和模型费用。请将授权限定在低权限专用环境，逐项检查产品自身的工具、插件、工作区信任和确认策略。Bridge 不替用户审批、不接受远端指定的可执行路径或参数。程序摘要只覆盖选定主文件，未覆盖依赖、包装器引用的程序及工作区。
