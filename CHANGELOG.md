# 更新记录

## Pajama Bridge 0.1.0

2026-12-13 · [双机四端验收和实测速度](docs/LAN.md)

- 常驻 MCP 复用固定证书的 TLS 连接，按请求索引回信，合并并发持久化提交，桌面收件改用长轮询。
- 本机固定任务已完成、信箱暂时离线时，保留结果并在恢复后补发，避免重新执行。见[断点接续](docs/SEGMENTS.md)。
- 支持独立配置目录和 Windows Antigravity 官方双行启动器，直接启动经本机登记的原生程序。

- [通用提示词](PROMPT.md) 由 CLI 和 MCP 初始化共用。支持同一机器或不同机器上的多个独立地址。
- 新增默认关闭的[会话路由](docs/RECEIVER.md)。限定来源和工作区，按请求号保留回信关系，区分已提交、已接收、完成和结果不确定。
- 采用 MIT 代码许可，保留品牌权利。新增四个地址的双向附件、乱序回信、超时、重启和撤销回归。

## Pajama Bridge 0.1.0-rc.1

历史预发行候选版 · 2026-12-13

- Mac 双击 Pajama Bridge.app，从顶栏选择私网地址创建信箱。Windows 双击 Pajama Bridge.exe，在托盘中粘贴一次性邀请。使用相同的 Rust 主面板，支持查看状态、收发消息、手动保存文件、离线补发、查看设备与退出。
- 为桌面地址提供原生通知和未读提示。Windows 默认无声并保留点击入口。修正授权被撤销后可能误报响应异常的问题，配对页使用高分辨率图标。
- 可选单文件 Rust 精简客户端，Apple Silicon 802,560 字节、Intel 931,152 字节、Windows x64 983,552 字节。Go 完整版提供主机、JSON CLI、独立 Agent 地址、stdio MCP 和默认关闭的本机授权任务。
- 附件上限 64 MiB，流式校验与落盘，旧内联附件可读。升级前停止所有进程并离线备份整个数据目录。请保留完整的 Mac 应用，避免将程序放进收件目录。

先核对 SHA256SUMS.txt，再阅读压缩包中的 docs/快速上手.md、docs/AGENTS.md 和 docs/TESTS.md。Windows 交叉构建，无发行商签名。Mac 为本地签名且未公证。Apple Silicon 原生验证，Intel 通过 Rosetta 抽测。GitHub 原生 CI 因账户计费限制未能启动。发版后的 Windows 与跨机 CLI 复测另见[验收记录](docs/TESTS.md)。
