# 构建、复测与发布

在干净检出根目录运行，使用 Go 1.26.12、Rust 1.94.1（含 rustfmt、Clippy）、Python 3.11+，按 `go.sum` 和 `lite/Cargo.lock` 获取依赖。macOS 需要 Xcode 命令行工具及对应 Rust target。Windows 原生构建用 x64 Visual Studio 开发者终端，安装 MSVC C++ 工具及 Windows SDK。构建工具仅开发时需要。

## 原生构建

```sh
# Apple Silicon
python3 scripts/build.py darwin arm64 dist
# Intel 机器或已有 x86_64-apple-darwin target 时
python3 scripts/build.py darwin amd64 dist-intel
```

```powershell
python scripts/build.py windows amd64 dist
cl /utf-8 /std:c11 tests\tray_notice.c user32.lib shell32.lib gdi32.lib comdlg32.lib advapi32.lib
.\tray_notice.exe
```

Go 使用 trimpath、禁用 CGO、移除调试符号和 build ID，Rust 使用体积优化、LTO、单 codegen unit、剥离符号和路径映射。对原始文件设置上限，完整版 8,900,000 字节、精简版 1,350,000 字节、Windows GUI 1,650,000 字节、Mac UI 主程序 800,000 字节。Mac 应用另含完整版和资源。Windows 使用仓库中已生成的多尺寸 ICO，只有源图改变时才在 Mac 运行 `python3 scripts/icons.py`。

本地 Windows 交叉构建可用 LLVM-MinGW（候选使用 Clang 23.1.7）、Rust 1.94.1 的 `x86_64-pc-windows-gnullvm` 标准库。将工具链 bin 加入当前 shell 的 PATH，`BRIDGE_WIN_SYSROOT` 指向含 `lib/rustlib/x86_64-pc-windows-gnullvm` 的根目录，`BRIDGE_STATIC_LIBS` 指向仅放置该工具链 x64 `libunwind.a` 的目录，然后执行上面的 Windows 构建命令。脚本检查 GUI 子系统及额外运行库。交叉构建不能替代 Windows 原生验收。

## 测试

```sh
go mod verify
gofmt -l main.go internal tests/receiverfixture
go vet ./...
go test -race ./...
cargo fmt --manifest-path lite/Cargo.toml --check
cargo clippy --locked --manifest-path lite/Cargo.toml --all-targets -- -D warnings
cargo test --locked --manifest-path lite/Cargo.toml
rustc --edition 2024 --test desktop/panel.rs -o panel-test
./panel-test
./dist/bridge self-test
./dist/bridge-lite self-test
python3 tests/integration.py dist/bridge --count 128
BRIDGE_LITE=dist/bridge-lite python3 tests/integration.py dist/bridge --count 128
python3 tests/recovery.py dist/bridge dist/bridge-lite
python3 tests/agents.py dist/bridge
./dist/bridge prompt | cmp - PROMPT.md
go build -o dist/receiver-fixture ./tests/receiverfixture
python3 tests/receiver.py dist/bridge dist/receiver-fixture --slow-approval
# macOS
'dist/Pajama Bridge.app/Contents/MacOS/PajamaBridge' --ui-check
python3 tests/panel.py 'dist/Pajama Bridge.app'
python3 tests/bench.py dist/bridge
BRIDGE_SOAK_SECONDS=300 go test -count=1 -v -run '^TestSoak$' -timeout 10m ./internal/bridge
```

Windows 使用 `go test ./...`、`python` 和 `.exe` 后缀，PowerShell 用 `$env:BRIDGE_LITE = "$PWD\dist\bridge-lite.exe"` 设置变量，结束后清除当前会话的该变量。迁移验证可用 `python3 tests/upgrade.py <旧版可执行文件> dist/bridge`，旧版基准为 d3a57d1。性能脚本依赖 macOS 的 ps。实机验收仍需在相同版本的两台设备上核对配对、双向文件哈希、图标、通知点击、拒绝权限、缩放和断网恢复。

## 只为 Agent 构建本地预览

只需 Go 和 Python。用单独目录存放预览，避免与已发布的同版本号候选混用。以下命令从当前源码在 Mac 上生成三种 CLI 预览包。目标标识对应操作系统和架构。每个压缩包包括同一份提示词、本机接入说明、测试边界、授权声明和可执行文件。它不含桌面 UI、已配对身份或真实用户配置。脚本会检查二进制中包含当前提示词，设置了 RELEASE_TAG 时会拒绝预览。

```sh
set -eu
for spec in darwin:arm64:Mac-Apple-Silicon/bridge darwin:amd64:Mac-Intel/bridge windows:amd64:Windows-x64/bridge.exe; do
  item=${spec##*:}
  target=${spec%:*}
  name=${item%/*}
  mkdir -p "dist/$name"
  GOOS=${target%:*} GOARCH=${target#*:} CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "dist/$item" .
  python3 scripts/package.py "$name" "dist/$name" packages/preview --agent-preview
done
(cd packages/preview && shasum -a 256 Pajama-Bridge-Agent-preview-*.zip > SHA256SUMS.txt)
python3 scripts/privacy.py HEAD packages/preview/*.zip
```

交叉构建仅供传到对应机器后测试。验收请参考[接收器复测](reports/RECEIVER-TESTS.md)。

## 发布

### 正式版

公开仓库使用人工发布。核对版本号、更新记录、工作树和已推送的提交，先通过完整原生矩阵与双机验收。将新版本标签指向已验证的同一提交。检查标签工作流的三个原生任务，下载各平台产物并比对程序摘要、测试结果、压缩文件与文档。在新目录中生成 `SHA256SUMS.txt` 并运行 `python3 scripts/privacy.py HEAD packages/*.zip`。核对标签和校验单后发布三个包及校验单，再从发布页独立下载并验证。公开发布不会使用私有预发行任务，不应覆盖已有标签。

### 历史私有候选

公开仓库的 Actions 只执行构建、测试及短期产物上传。未打标签的整包以 snapshot 命名，避免与同一版本常量的旧发布包混淆。现有候选发布任务要求私有仓库和匹配的版本标签，公开可见性下不会创建 Release。下列历史流程仅用于获授权的私有候选版，不应复用旧标签。

1. 确保版本在 `internal/bridge/state.go`、`lite/Cargo.toml` 和锁文件中一致，更新 Mac Info.plist 版本和构建编号、变更记录、报告、第三方声明。使用干净的同一提交在三个目标测试。`python3 scripts/privacy.py main` 检查 main 历史中常见泄漏模式，另行人工检查素材、提交者信息、其他分支、标签和发布记录。
2. `main` 推送、PR 和手动运行执行原生矩阵。工作流在私有仓库且版本标签匹配 `vX.Y.Z-rc.N` 时才能发布预发行版。推送标签或在该标签手动运行并选 publish。三项原生任务全部成功才归并发布，失败后不自动降级。不要复用已发布标签。
3. Actions 无法启动时，只有在获得本地候选授权后，才从相同源码构建并手动发布私有预发行版。必须明确未验收平台和交叉构建范围，保留校验单。示例命令假设三个已测输出目录位于 `dist` 下。

```sh
set -eu
export RELEASE_TAG=v0.1.0-rc.1
test "$(gh repo view --json visibility --jq .visibility)" = PRIVATE
test "$(git rev-parse "$RELEASE_TAG^{commit}")" = "$(git rev-parse HEAD)"
mkdir packages
for name in Mac-Apple-Silicon Mac-Intel Windows-x64; do
  python3 scripts/package.py "$name" "dist/$name" packages
done
(cd packages && shasum -a 256 Pajama-Bridge-*.zip > SHA256SUMS.txt)
python3 scripts/privacy.py HEAD packages/*.zip
gh release create "$RELEASE_TAG" --verify-tag --prerelease --title "Pajama Bridge $RELEASE_TAG" --notes-file docs/CHANGELOG.md packages/*.zip packages/SHA256SUMS.txt
gh release download "$RELEASE_TAG" --dir verify
(cd verify && shasum -a 256 -c SHA256SUMS.txt)
```

打包脚本按白名单收集文件，固定 ZIP 元数据并重新读取逐字节校验。同一组输入可重打包。不同操作系统、编译工具链、签名和 SDK 可能产生不同的二进制文件，不能假定跨工具链散列相同。
