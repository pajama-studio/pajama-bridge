# 源码导航与贡献

## 仓库结构

| 路径 | 职责 |
| --- | --- |
| [main.go](https://github.com/pajama-studio/pajama-bridge/blob/main/main.go) | 编译时嵌入 [PROMPT.md](../PROMPT.md)，启动完整版 CLI |
| [internal/bridge](https://github.com/pajama-studio/pajama-bridge/tree/main/internal/bridge) | Go 信箱、存储、客户端、MCP 与会话路由。单元测试与实现放在一起 |
| [lite](https://github.com/pajama-studio/pajama-bridge/tree/main/lite) | Rust 精简客户端、托盘通信和通知游标 |
| [desktop](https://github.com/pajama-studio/pajama-bridge/tree/main/desktop) | Rust 共享面板、AppKit 和 Win32 适配、图标资源 |
| [scripts](https://github.com/pajama-studio/pajama-bridge/tree/main/scripts) | 构建、打包、隐私检查 |
| [tests](https://github.com/pajama-studio/pajama-bridge/tree/main/tests) | 跨进程集成、端到端测试和性能基准 |
| [docs](README.md) | 使用指南、配置样例、测试报告和第三方声明 |

## 提交改动

欢迎提交可复现的问题和小范围的改进。先阅读[规格](SPEC.md)与[威胁边界](SECURITY.md)。涉及协议、存储、隐私或新权限的变更请先更新验收矩阵。共享面板行为放在 Rust，系统集成放在各自适配层。评审应能单独验证一项功能和它的回归用例。

- 使用临时目录、随机回环端口与合成数据。请勿提交真实邀请、用户路径、个人截图、配置、二进制缓存或自己的身份材料。不要为测试修改系统保护。
- 按[构建说明](BUILD.md)运行格式化、静态检查、测试和体积检查。平台专用变更附该平台复测结果，注明未执行部分。新增依赖须解释必要性、更新锁文件和许可声明，并记录可执行文件实际大小。
- 变更说明列出动机、兼容性、迁移或回滚方式及测试证据。安全问题走私密渠道，见 [SECURITY.md](SECURITY.md)。
- 正式版采用 `MAJOR.MINOR.PATCH`，候选版追加 `-rc.N`。0.x 期间协议或磁盘结构变更须记录兼容范围和备份恢复流程。候选标签与资产不覆盖，修复后增加候选号。未经维护者确认不发布新包。

提交的代码和文档沿用 [MIT 许可](../LICENSE)。请勿引入来源不明的代码或素材。补充依赖时附上许可与来源。品牌及图标见 [NOTICE](legal/NOTICE.md)。
