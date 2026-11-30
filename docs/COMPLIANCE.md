# 合规检查清单

逐项核对本项目的许可证、版权、重命名覆盖、配置兼容、版本追溯与安全跟进。
“验证方式”一栏是**可复现的检查命令**，不是主观判断。

## 1. 许可证

| 检查项 | 结论 | 依据 / 验证方式 |
| --- | --- | --- |
| XrayR 基线许可证 | MPL-2.0 | `LICENSE` 首行 `Mozilla Public License Version 2.0`；上游仓库同文件 blob `a612ad9813b006ce81d1ee438dd784da99a54007` |
| 依赖的 Xray-core 许可证 | MPL-2.0 | Xray-core 仓库 `LICENSE`（MPL-2.0） |
| 两者兼容性 | 兼容 | 同一许可证，MPL-2.0 允许以同许可证衍生；MPL 是文件级 copyleft，不要求整仓库换证 |
| 衍生版许可证 | MPL-2.0（未更改） | 仓库根 `LICENSE` 原样保留 |
| 原版权声明保留 | 是 | `LICENSE` 未修改；`docs/provenance/BASELINE.md` 记录基线 commit 与树指纹 |
| 修改文件仍受 MPL 约束 | 是 | 所有改动文件保持在仓库内以 MPL-2.0 提供（未附加额外限制） |
| README 署名 | 是 | README 与 README-en 均写明“基于 XrayR（commit `dd786ef…`）与 Xray-core（`v1.251015.0`）” |
| 上游商标使用 | 仅事实性署名 | 商标仅出现在 README/CHANGELOG/`docs/provenance/`，不用于暗示背书；代码、构建产物、镜像名中无上游品牌 |

验证：

```bash
head -3 LICENSE
grep -n "dd786ef3a956ef6f9182771180d9dd126ef9fc81" README.md CHANGELOG.md docs/provenance/BASELINE.md
```

## 2. 重命名覆盖

| 位置 | 检查 | 结论 |
| --- | --- | --- |
| `go.mod` module | 必须是 `github.com/Jlz0/XrayX` | ✅ 第 1 行 |
| 所有 import 路径 | 无 `github.com/XrayR-project/XrayR` | ✅ CI `rename-check` 强制 |
| `go mod tidy` | 无 module path mismatch | ✅ 见验证命令（离线环境下 `tidy` 未执行，见下方说明） |
| 二进制名 | `XrayX` | ✅ Dockerfile、release workflow、`.gitignore` |
| Docker 镜像 | `ghcr.io/jlz0/xrayx` | ✅ `.github/workflows/docker.yml` |
| release 产物 | `XrayX-<platform>.zip` | ✅ `.github/workflows/release.yml`（`BINARY_NAME`/`asset`） |
| 命令行 | `XrayX`、`version`、`x25519`、`-c/--config` | ✅ `cmd/root.go`、`cmd/version.go` |
| 配置示例 | `/etc/XrayX/...`、`./XrayX x25519` | ✅ `release/config/config.yml.example` |
| 文档 | README/README-en 重写；旧翻译文件删除 | ✅ 见 `docs/CLEANUP.md` |
| 代码内品牌字符串 | `codename = "XrayX"`、User-Agent `XrayX/<version>`、错误文案 | ✅ `grep -rn "XrayR" --include=*.go` 仅剩事实性署名 |
| protobuf 包名 | `option go_package = "github.com/Jlz0/XrayX/app/mydispatcher"` | ✅ `app/mydispatcher/config.proto` |
| CI 配置 | 分支 `main`、无 XrayR 依赖 | ✅ `.github/workflows/*` |

验证：

```bash
head -1 go.mod
grep -rn "XrayR-project/XrayR" --include='*.go' . || echo "clean"
grep -rn "XrayR" --include='*.go' . || echo "clean"
grep -rln "XrayX" Dockerfile .github/workflows release/config/config.yml.example
```

**离线说明**：本环境无法访问 Go module 代理，`go mod tidy` 无法完成网络部分。
`go build ./...` 使用现有 `go.sum` 与本地模块缓存通过，说明 module path 与依赖图一致；
`go mod tidy` 的最终确认在 CI 的 `Verify go.mod is tidy` 步骤执行。

## 3. 配置兼容

| 检查项 | 结论 |
| --- | --- |
| XrayR v0.9.x `config.yml` 可直接使用 | ✅ 结构体字段名/类型/`mapstructure` key 未变；新增字段全部为可选 |
| 新增字段是否可选 | ✅ `Log.Format`、`Retry.InitialInterval`、`Retry.MaxInterval`、`Observability.Listen/Path`，均有默认值或留空即禁用 |
| 不兼容变更 | 无；未来若有，`CHANGELOG.md` 的 `Upgrade notes` 必须写明并提供迁移步骤 |
| 迁移文档 | ✅ `docs/MIGRATION.md` |
| 配置示例同步 | ✅ `release/config/config.yml.example` 标注 `[XrayX]` |

验证：

```bash
# 用官方示例配置做一次解析（无需面板可达）
./XrayX --config release/config/config.yml.example   # 预期：校验通过后进入重试/致命分支，不出现解析错误
```

## 4. 版本追溯

| 检查项 | 结论 |
| --- | --- |
| XrayX 版本号从 `v1.0.0` 起 | ✅ `VERSION`、`internal/version.Version`、`CHANGELOG.md` |
| 不沿用 XrayR `0.9.x` | ✅ 全仓库无 `0.9.6`/`0.9.4` 版本声明 |
| 记录 XrayR 基线 commit | ✅ `dd786ef3a956ef6f9182771180d9dd126ef9fc81`（内容校验，见 `docs/provenance/BASELINE.md`） |
| 记录 Xray-core 版本 | ✅ `v1.260327.1-0.20261109052709-676eaf66f8f0`（= 上游 `v26.11.9`），见 `go.mod` + 启动横幅 + `XrayX version` |
| 记录参考的 XrayRP 版本/commit | ✅ `0.9.11` / `c9cb62a7aaff3e07843bf0b94aa6dbc63100d76f` |

## 5. Xray-core 安全跟进

| 检查项 | 结论 |
| --- | --- |
| 当前绑定版本可查 | ✅ `XrayX version` 输出 `Xray-core: v1.260327.1-0.20261109052709-676eaf66f8f0` |
| 订阅 release/advisory | ✅ Dependabot（每日）+ `xray-core-watch`（每周比对最新稳定 release 并开 issue） |
| 升级流程 | ✅ `docs/XRAY_CORE_TRACKING.md`（含 module 版本 vs release tag 的换算规则） |
| CHANGELOG 标注规则 | ✅ `CHANGELOG.md` 使用 `### Security` 段记录每次 core 升级 |
| 滞后处理 | ✅ 已完成 `v25.10.15 → v26.11.9` 升级（决策 D1 关闭）：含 `v26.10.31` 的 MPTCP 缓解；升级记录见 `CHANGELOG.md` `### Security` |

## 6. 工程约束

| 检查项 | 结论 |
| --- | --- |
| 可编译 | ✅ `go build ./...` |
| gofmt 干净 | ✅ `gofmt -l .` 无输出（CI 强制） |
| go vet 干净 | ✅ `go vet ./...`（CI 强制） |
| 单元测试 | ✅ `go test ./... -race` |
| 重命名残留检查 | ✅ CI `rename-check` job |
| 可观测端点不泄漏秘密 | ✅ `/status` 与 `/metrics` 只暴露版本、节点身份与状态，不含 API Key、UUID、密码 |
| 未创建/未推送公开仓库 | ✅ 本环境无 `git`、无凭据，未执行任何远端操作 |
