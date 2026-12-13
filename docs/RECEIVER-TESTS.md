# 多 Agent 接收器复测

**2026-12-13 · 本地开发分支 `codex/local-agent-receiver`，实现截至 `3212811`。** 对照 [MULTI-AGENT-ACCEPTANCE](MULTI-AGENT-ACCEPTANCE.md)（`965f409`、`84e8bf4`）。配置见[接收器说明](RECEIVER.md)。

## 最重要的结论

**Antigravity 正在运行的原桌面主会话能否自动消费普通 Agent 消息，仍待实际 App 证明。** 这轮没有向用户现有会话投递，未安装任何 Hook、MCP、Sidecar 或登录项，未启动付费模型、改登录或关闭用户的 Connection。可以核对官方入口，并在独立进程中验证 Bridge 发给哪一个 ID、何时放行正文和如何确认完成。仅有 `agentapi` 成功退出不能证明原会话读到消息。

| 目标 | 本轮证据 | 还缺什么 |
|---|---|---|
| Mac Antigravity App 2.39.0 | 发现一份运行中的 App，另有未运行的 IDE 2.10.0。真实 agentapi 的 `get-conversation-metadata --help`、`send-message --help` 可用 | 独立测试 App 内由用户启用 [Sidecar](https://antigravity.google/docs/sidecars/#agentapi)、[Hook](https://antigravity.google/docs/hooks/) 与 [MCP](https://antigravity.google/docs/mcp/)，实际核对传入字段、审批和取件时机 |
| 空闲原主会话甲 | 模拟通知与回调，短码 1 成功取回，真实桌面确认数 **0** | 乙在前台，甲无人操作时自动开始，甲回传短码和 seq。若下一轮才消费，记为需下一轮 |
| 忙碌原主会话甲 | 延迟模拟回调，短码 2 正确，前一项完成前后一项未发出。真实桌面确认数 **0** | 实测甲原有工作中普通消息是立即到达、排队还是丢弃。核对仅回一次 |
| 同工作区乙、子会话 | 模拟相同工作区和不同顶层 ID、相同根 ID 的子会话、CLI 和 IDE 路径均拒绝。错误 Post 不触发确认 | 真机把乙切到前台，确认没有误投、历史副本或新会话 |
| 已退出的 App | 未授权 `wake` 被拒，未指定应用的路由没有启动，未启动时请求保持 pending | 实测用户允许的固定应用启动、Sidecar 就绪和原会话后续回调。未执行实际 GUI 启动 |
| Antigravity CLI 和 IDE | 未发现独立 agy。仅对 [ACP](https://antigravity.google/docs/ide/extensions/acp/) 协议替身跑通 CLI 分支 | 安装有原生 agy 的测试环境另验。导入桌面历史和 IDE 打开窗口均不计入桌面确认 |
| Windows / 两台实体电脑 / 两个真实账号 | 仅交叉构建 Windows x64。此次物理验收数 **0** | 分别在两端测试发现、身份、系统登录及休眠恢复、App 和 CLI。旧候选版跨机验收不外推 |

## 真正运行过的 Codex CLI

一台 Apple Silicon Mac，macOS 26.4.1，Go 1.26.12，Python 3.11.5。CLI 为终端版 0.154.0 与应用附带版 0.177.3。分别用 `probe` 生成本机 [app-server](https://developers.openai.com/codex/app-server/) 稳定与实验接口描述。二者都提供读取、续接、新建线程及启动回合，`ThreadQueueAdd` 在这两套生成结果中都仅出现于实验接口。未调用实验队列，也未推断桌面能接收外部队列。

[tests/codex_local.py](../tests/codex_local.py) 运行真实 Bridge、真实本地 Codex 进程和回环 HTTP 模型响应替身。每个配置有独立临时 HOME、CODEX_HOME 和工作区。后端断言请求不带 Authorization，按当前用户输入中的随机短码回应。只在临时配置用 `thread/list` 取得本轮线程。全程没有使用真实模型会话、私有 API 或窗口注入。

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

[tests/receiver.py](../tests/receiver.py) 和 [Go 协议替身](../tests/receiverfixture/main.go) 在临时目录内运行真实 TLS 信箱、CLI、多个 stdio MCP、接收器和 Hook 处理程序。PATH 仅含测试替身。A、B 代表 Codex，C 代表 agy CLI，D 代表桌面接收地址。测试中同名 mac、pc 是目录标签。外部应用、工具回调和忙碌状态使用合成输入。最终构建重复跑了三轮，下面每行按一轮计。后两轮还验证四份 JSON 示例的入口、参数、匹配器和工具名一致。

| 场景 | 结果 |
|---|---|
| A ↔ B，A ↔ C，B ↔ C | 6 个方向各 1 条，6 个关联终态，未观察到错投或重复处理 |
| A 同时发 B 和 C，A 的另一个来源也给 B | 3 个待处理请求，C 先回，B 串行回 2 条。两个独立 MCP 发件进程，关闭并重开第一个后按原来源领取，另一来源被拒 |
| 桌面 D | 7 个请求，2 完成、1 目标拒绝、1 超时、1 取件前中断、1 元数据不可用待取、1 移除绑定后拒绝。5 次模拟 send-message，参数中没有请求正文。票据重放、错误序号、缺证明、错误目录和会话被拒 |
| 整个信箱离线 | `network_error`，无备用通道。恢复后同 ID 发送两次仅执行 1 次，修改内容返回 `id_conflict` |
| 回合进行中信箱掉线 | 执行 1 次，终态已写入本地日志。重启信箱和接收器后同一回信补交成功 |
| 进程崩溃与忙碌 | 执行中杀死接收器，重启后回 `uncertain`，执行计数仍为 1。模拟 active 时不投，变为空闲后处理 1 次。超时不自动重跑 |
| 权限与异常 | 未知地址、未登记路由、错误来源、越权工作区、其他会话、未登录、审批请求、EOF、授权前旧消息、二进制被替换、撤销来源逐项验证。撤销后没有调用目标。独立任务和仅待取各验证 1 次 |

另外，Go 竞态测试连续 3 轮通过，含桌面主会话限制、同一请求同时争用 4 个来源、错误回合完成事件和 UTF-8 结果上限。`go vet` 在 Mac 及 Windows 目标通过。`go mod verify` 和 `actionlint` 通过。工作流增加隔离接收器测试，本轮没有推送或运行 GitHub Actions。

Go 完整版和 Rust Lite 各跑 48 次并发发送（24 文件、8 个工作线程）、12 次同 ID 竞态、分页、证书固定、持久撤销、断线补发和 1 MiB 上传到 65,536 字节时中断恢复。常规 MCP 的 14 个工具、1 MiB 文件、游标重开及固定任务授权回归通过。新接收器没有改动 Lite 协议或桌面 UI。

| Go 完整版原始程序 | 字节 | 验证范围 |
|---|---:|---|
| macOS arm64 | 7,523,746 | 原生自检、协议与本地 CLI 测试 |
| macOS amd64 | 8,121,184 | 交叉编译与路径、大小检查 |
| Windows amd64 | 8,314,880 | 交叉编译与路径、大小检查 |

构建沿用 `CGO_ENABLED=0`、`-trimpath -buildvcs=false -ldflags="-s -w -buildid="` 和 8,900,000 字节门槛。开发分支保留仓库原版本常量，判断功能以提交和 `bridge help` 为准。这些都是隔离验证文件，没有替换用户安装包或发布标签。

## 复跑

在一次性测试目录构建，以下为 macOS 示例。Windows 在 PowerShell 中把可执行文件名加上 `.exe`，用 `python` 运行隔离替身测试。不要在现用会话或生产工作区测试真实投递。

```sh
lab="$(mktemp -d)"
go test -race -count=3 ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$lab/bridge" .
go build -o "$lab/fixture" ./tests/receiverfixture
"$lab/bridge" self-test
python3 tests/receiver.py "$lab/bridge" "$lab/fixture"
python3 tests/agents.py "$lab/bridge"
python3 tests/integration.py "$lab/bridge" --count 48
```

可选的真实 Codex CLI 核对需要提供两个已核实的本机原生可执行文件的绝对路径，不传邀请或账号。未传第二个 CLI 时仅跑单个版本的未登录和续接测试。

```sh
python3 tests/codex_local.py "$lab/bridge" "$CODEX_TERMINAL_BIN" "$CODEX_APP_BIN"
```

真实 Antigravity 验收请依照[两主会话步骤](MULTI-AGENT-ACCEPTANCE.md#最小实测)进行。仅记录测试别名、短码、请求和回信序号、匿名会话引用、实际消费时机和终态。禁止在报告中保存消息原文、账号、身份文件、票据、原始 Hook 输入或用户路径。
