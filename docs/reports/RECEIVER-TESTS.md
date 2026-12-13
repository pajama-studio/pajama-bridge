# 多 Agent 接收器复测

[0.1.0 双机复测](LAN.md)覆盖四端 12 个方向、Windows 指定原会话、断线补发与局域网性能。下文保留此前测试和各自的版本范围。

**2026-12-13 · 本地开发分支 `codex/local-agent-receiver`，可执行程序源码 `e39bf52`，文档和跨接口测试在后续提交补充。** 对照 [MULTI-AGENT-ACCEPTANCE](MULTI-AGENT-ACCEPTANCE.md)（`965f409`、`84e8bf4`）。配置见[接收器说明](../RECEIVER.md)。

## 最重要的结论

[真实四端互通](FOUR-AGENTS.md)已覆盖 Mac 与 Windows 的 12 个有向组合。该轮由普通 MCP 与 JSON CLI 主动收发。下面对接收器的验证单独统计。

**[Mac 原桌面双会话实测](DESKTOP-CHECK.md)通过了空闲和工作中两种情况。** 经允许只在新建的测试项目内用两个主会话，保留用户正在使用的 Connection。两次正式投递都由同一个已绑定的甲自动收取并按原序号回信，乙在前台。甲首次使用两个工具需要本机审批。测试后恢复配置，未保留测试服务。测量版本和首次超时见实测明细。仅有 `agentapi` 成功退出不算原会话已读。

| 目标 | 本轮证据 | 还缺什么 |
|---|---|---|
| Mac Antigravity App 2.39.0 | 真实 [Sidecar](https://antigravity.google/docs/sidecars/#agentapi)、[Hook](https://antigravity.google/docs/hooks/) 与 [MCP](https://antigravity.google/docs/mcp/) 联动，普通 Agent 消息触发目标取件和回信 | 其他版本和最终打包程序的桌面复测 |
| 空闲原主会话甲 | 1 次，5 → 6，短码一致，信箱收到回信耗时 15.65 秒 | 更多样本与长时间空闲 |
| 忙碌原主会话甲 | 1 次，7 → 8，短码一致，19.73 秒，早于原任务结束约 20.49 秒 | 本轮工作为执行等待命令，未涵盖计算密集型工作和人工审批中 |
| 同工作区乙、子会话 | 两次乙在前台，乙没有新消息，项目未观察到新副本。协议替身另测子会话、不同 ID 和错误回调均不能认领 | 子会话拒绝尚未做真实桌面复测 |
| 已退出的 App | 未授权 `wake` 被拒，未启动时请求保持待取 | 经允许的应用冷启动、Sidecar 就绪和原会话后续回调 |
| Antigravity CLI 和 IDE | 未发现独立 agy，仅对 [ACP](https://antigravity.google/docs/ide/extensions/acp/) 协议替身跑通 CLI 分支 | 安装有原生 agy 的测试环境另验。导入桌面历史和 IDE 打开窗口均不计入桌面确认 |
| Windows / 两台实体电脑 / 两个真实账号 | Windows x64 在真实设备验证了普通 MCP 与 CLI，指定主会话的自动接收器仅在 Mac 实测 | Windows 上独立 Agent 地址与授权、系统登录及休眠恢复、App 和 CLI。旧候选版跨机验收不外推 |

## 真正运行过的 Codex CLI

一台 Apple Silicon Mac，macOS 26.4.1，Go 1.26.12，Python 3.11.5。CLI 为终端版 0.154.0 与应用附带版 0.177.3。分别用 `probe` 生成本机 [app-server](https://developers.openai.com/codex/app-server/) 稳定与实验接口描述。二者都提供读取、续接、新建线程及启动回合，`ThreadQueueAdd` 在这两套生成结果中都仅出现于实验接口。未调用实验队列，也未推断桌面能接收外部队列。

[tests/codex_local.py](https://github.com/pajama-studio/pajama-bridge/blob/main/tests/codex_local.py) 运行真实 Bridge、真实本地 Codex 进程和回环 HTTP 模型响应替身。每个配置有独立临时 HOME、CODEX_HOME 和工作区。后端断言请求不带 Authorization，按当前用户输入中的随机短码回应。只在临时配置用 `thread/list` 取得本轮线程。全程没有使用真实模型会话、私有 API 或窗口注入。

- 两个版本各自测了 1 次未登录、1 次新建和 1 次续接。均得到 `pending_manual/login_required`、`completed/independent_task`、`completed/codex_thread`。续接前后线程摘要相同，回合摘要不同。
- 另用同一台 Mac 上的两个独立配置 A 和 B 分别运行两版 CLI。四次短码全部匹配，信箱记录如下。每次拒绝错误来源领取，续接后仍各自只有一个测试线程。由测试驱动程序以原线程 ID 作为 `--source` 领取，未验证原发起模型自己发起工具调用或 GUI 自动追加。

| 方向 | 请求 seq | 回信 seq | 实际处理 |
|---|---:|---:|---|
| A → B | 1 | 2 | B 新建本地任务 |
| B → A | 3 | 4 | A 新建本地任务 |
| A → B | 5 | 6 | B 续接同一个本地线程 |
| B → A | 7 | 8 | A 续接同一个本地线程 |

合计 8 个真实 CLI 回合，4 个独立任务，4 次同线程续接，另有 2 次未登录待处理。模型响应是测试程序生成的固定数据。两套本机配置不代表两台机器或真实跨账号登录。

## Bridge 隔离进程验收

[tests/receiver.py](https://github.com/pajama-studio/pajama-bridge/blob/main/tests/receiver.py) 和 [Go 协议替身](https://github.com/pajama-studio/pajama-bridge/blob/main/tests/receiverfixture/main.go) 在临时目录内运行真实 TLS 信箱、CLI、多个 stdio MCP、接收器和 Hook 处理程序。PATH 仅含测试替身。A、B 代表 Codex，C、D 代表 agy CLI。另用 D 跑桌面接收器。mac、pc 是两份隔离的目录配置。这里的外部应用、工具回调和忙碌状态使用合成输入。下表为本轮结果，另核对四份 JSON 示例的入口、参数、匹配器和工具名。

| 场景 | 结果 |
|---|---|
| 四个 CLI 地址两两互发 | 12 个方向各 1 条，12 个关联终态，未观察到错投或重复处理 |
| A 同时发 B 和 C，A 的另一个来源也给 B | 3 个待处理请求，C 先回，B 串行回 2 条。两个独立 MCP 发件进程，关闭并重开第一个后按原来源领取，另一来源被拒 |
| 桌面 D | 7 个请求，2 完成、1 目标拒绝、1 超时、1 取件前中断、1 元数据不可用待取、1 移除绑定后拒绝。5 次模拟 send-message，参数中没有请求正文。票据重放、错误序号、缺证明、错误目录和会话被拒。单次审批延迟 41 秒后成功取件 |
| 整个信箱离线 | `network_error`，无备用通道。恢复后同 ID 发送两次仅执行 1 次，修改内容返回 `id_conflict` |
| 回合进行中信箱掉线 | 执行 1 次，终态已写入本地日志。重启信箱和接收器后同一回信补交成功 |
| 进程崩溃与忙碌 | 执行中杀死接收器，重启后回 `uncertain`，执行计数仍为 1。模拟 active 时不投，变为空闲后处理 1 次。超时不自动重跑 |
| 权限与异常 | 未知地址、未登记路由、错误来源、越权工作区、其他会话、未登录、审批请求、EOF、授权前旧消息、二进制被替换、撤销来源逐项验证。撤销后没有调用目标。独立任务和仅待取各验证 1 次 |

[tests/agents.py](https://github.com/pajama-studio/pajama-bridge/blob/main/tests/agents.py) 单独启动四个普通 stdio MCP 进程，使用 mac-codex、mac-anti、win-codex、win-anti 四个地址。逐个核对本地身份、MCP 初始化说明、`bridge --agent NAME prompt` 和 [PROMPT.md](../../PROMPT.md) 一致，说明中不含配对邀请。12 个方向各发送一次请求、一次同 ID 重试、一次关联回信和一个中文名随机附件。初版每份 65,536 字节，四端验收时提高到 1,048,576 字节，并额外检查回信中的附件序号、完整哈希与短码，验证篡改原请求序号会被拒绝。12 份附件逐字节相符，信箱共 36 条，每个地址只能看到与自身有关的 18 条。此为真实进程和协议覆盖，没有启动四个模型。

另加两个与产品无关的地址 `reviewer` 和 `planner`。前者只用本机 JSON CLI，每条命令独立启动，后者是独立 stdio MCP 进程。两边各主动发出一条请求、按序号回信，四条历史顺序一致。命令行端在新进程恢复游标后准确取得反向请求。未配对时索取带身份的提示返回 `not_configured`。测试程序按提示覆盖接口，没有用真实第三方模型评估阅读理解。

另外，Go 竞态测试连续 3 轮通过，含桌面主会话限制、同一请求同时争用 4 个来源、错误回合完成事件和 UTF-8 结果上限。`go vet` 在 Mac 及 Windows 目标通过。`go mod verify` 和 `actionlint` 通过。工作流增加隔离接收器测试，本轮没有推送或运行 GitHub Actions。

Go 完整版和 Rust Lite 各跑 48 次并发发送（24 文件、8 个工作线程）、12 次同 ID 竞态、分页、证书固定、持久撤销、断线补发和 1 MiB 上传到 65,536 字节时中断恢复。常规 MCP 的 14 个工具、1 MiB 文件、游标重开及固定任务授权回归通过。新接收器没有改动 Lite 协议或桌面 UI。

| Go 完整版原始程序 | 字节 | 验证范围 |
|---|---:|---|
| macOS arm64 | 7,540,258 | 原生自检、协议与本地 CLI 测试 |
| macOS amd64 | 8,125,280 | 交叉编译，Apple Silicon 通过 Rosetta 转译跑自检、提示词、四地址、跨接口与接收器协议测试，尚未在 Intel 硬件运行 |
| Windows amd64 | 8,320,000 | 交叉编译，在 Windows x64 进行普通 MCP 和 CLI 跨机实测 |

构建沿用 `CGO_ENABLED=0`、`-trimpath -buildvcs=false -ldflags="-s -w -buildid="` 和 8,900,000 字节门槛。开发分支保留仓库原版本常量，判断功能以提交和 `bridge help` 为准。这些都是隔离验证文件，没有替换用户安装包或发布标签。三份 Agent 预览 ZIP 按白名单独立打包，解压后复核可执行文件和提示词。Mac 另从源码构建完整应用，临时签名、菜单和图标自检通过。首次尝试用普通调试路径编出的 Lite 被路径检查拒绝，已使用标准构建参数重建，预览包仅含完整版 CLI。

## 复跑

在一次性测试目录构建，以下为 macOS 示例。Windows 在 PowerShell 中把可执行文件名加上 `.exe`，用 `python` 运行隔离替身测试。不要在现用会话或生产工作区测试真实投递。

```sh
lab="$(mktemp -d)"
go test -race -count=3 ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$lab/bridge" .
go build -o "$lab/fixture" ./tests/receiverfixture
"$lab/bridge" self-test
"$lab/bridge" prompt | cmp - PROMPT.md
python3 tests/receiver.py "$lab/bridge" "$lab/fixture" --slow-approval
python3 tests/agents.py "$lab/bridge"
python3 tests/integration.py "$lab/bridge" --count 48
```

可选的真实 Codex CLI 核对需要提供两个已核实的本机原生可执行文件的绝对路径，不传邀请或账号。未传第二个 CLI 时仅跑单个版本的未登录和续接测试。

```sh
python3 tests/codex_local.py "$lab/bridge" "$CODEX_TERMINAL_BIN" "$CODEX_APP_BIN"
```

真实 Antigravity 验收请依照[两主会话步骤](MULTI-AGENT-ACCEPTANCE.md#最小实测)进行。仅记录测试别名、短码、请求和回信序号、匿名会话引用、实际消费时机和终态。禁止在报告中保存消息原文、账号、身份文件、票据、原始 Hook 输入或用户路径。
