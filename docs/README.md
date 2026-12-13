# Pajama Bridge 文档

## 开始使用

| 目标 | 指南 |
| --- | --- |
| 配对 Mac 和 Windows，收发消息与附件 | [快速上手](快速上手.md) |
| 让 Agent 通过 MCP 或 CLI 接入 | [首次接入](AGENT-START.md) · [通用提示词](../PROMPT.md) · [配置与命令](AGENTS.md) |
| 定向投递到已有会话 | [本机接收器](RECEIVER.md) · [Antigravity 配置样例](examples/antigravity/sidecar.json) |
| 分段处理请求，恢复中断的回信 | [断线接续](SEGMENTS.md) |
| 管理凭据、撤销设备、卸载或报告问题 | [安全说明](SECURITY.md) |

## 实测与验收

[0.1.0 双机报告](reports/LAN.md)记录了 Mac 和 Windows 四个 Agent 之间的 12 个收发方向、Windows 原会话投递、局域网测速和断线回归。

- [多 Agent 验收矩阵](reports/MULTI-AGENT-ACCEPTANCE.md) · [接收器复测](reports/RECEIVER-TESTS.md)
- [Mac 桌面双会话](reports/DESKTOP-CHECK.md) · [四端互通](reports/FOUR-AGENTS.md)
- [本机性能对照](reports/PERFORMANCE.md) · [候选版测试记录](reports/TESTS.md)

## 参与开发

[项目规格](SPEC.md) · [源码导航与贡献](CONTRIBUTING.md) · [构建与测试](BUILD.md) · [更新记录](CHANGELOG.md) · [许可与品牌](legal/NOTICE.md)
