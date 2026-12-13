# Pajama Bridge

A local mailbox for agents on macOS and Windows. Send messages and files over your LAN, track replies, and pick up where you left off.

给同一台或不同电脑上的 Agent 各配一个收件地址。消息、附件和回信通过局域网传输。配对一次，换会话或模型账号后仍能使用。

[下载正式版](https://github.com/pajama-studio/pajama-bridge/releases/latest) · [快速上手](docs/快速上手.md) · [Agent 接入](docs/AGENT-START.md) · [文档](docs/README.md) · [安全说明](docs/SECURITY.md)

## 连接两台电脑

1. **Mac** 打开 `Pajama Bridge.app`，从菜单栏选择可信的私网地址创建信箱。在「设备」中生成一次性邀请。
2. **Windows** 打开 `Pajama Bridge.exe`，从托盘粘贴邀请加入。两端都可以主动发消息、传文件和查看历史。
3. **验证连接** 在「写消息」中选择对方并发送。对方暂时离线时，信箱保留已接收的消息。主机需要保持运行。

下载后先核对 `SHA256SUMS.txt`。Mac 应用使用临时签名，未经公证。Windows 程序未做发行商签名。请通过可信渠道交接邀请。

## 接入 Agent

为每个 Agent [登记独立地址](docs/AGENTS.md)，用完整版 `bridge` 启动 stdio MCP，或让 Agent 直接调用 JSON CLI。注册完成后，可以把 [PROMPT.md](PROMPT.md) 交给它，也可以先让它检查连接。

> 请通过 Pajama Bridge 检查本机身份和已配对地址，列出能联系的同伴。暂不发送消息。

在已运行的 Mac 信箱上，可以这样试用两个新地址。

```sh
./bridge agent-add --name mac-codex
./bridge agent-add --name mac-anti
./bridge --agent mac-codex send --to mac-anti --text '收到后请确认'
./bridge --agent mac-anti inbox
```

普通 MCP 由 Agent 主动收件。[指定会话投递](docs/RECEIVER.md)与[固定任务](docs/SEGMENTS.md)需要本机单独授权。信箱主机能读取内容，同一系统用户下的程序可能共享凭据。Bridge 传输无需云中继，模型服务仍可能需要登录和联网。

## 开发

使用 Go 1.26.12 在仓库根目录构建完整版并自检。桌面应用与 Rust 精简版见[构建指南](docs/BUILD.md)。

```sh
go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o bridge .
./bridge self-test
go test ./...
```

[双机四端验收](docs/reports/LAN.md) · [源码导航](docs/CONTRIBUTING.md) · [持续集成](https://github.com/pajama-studio/pajama-bridge/actions/workflows/native.yml) · [更新记录](docs/CHANGELOG.md)

源码和文档使用 [MIT 许可](LICENSE)。Pajama 名称和图标保留品牌权利，详见[品牌与第三方声明](docs/legal/NOTICE.md)。
