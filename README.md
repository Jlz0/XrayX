# XrayX

XrayX 是一个**面板后端框架**：对接 sspanel-uim、v2board 等面板，拉取节点与用户配置，驱动 Xray-core 运行。
它是 [XrayR](https://github.com/XrayR-project/XrayR)（已废弃）官方版的独立衍生项目，**不是** XrayR 的上游跟踪分支，
也**不是**代理核心。

- 当前版本：`v1.0.0`
- 基线：XrayR `dd786ef3a956ef6f9182771180d9dd126ef9fc81`（2025-12-08，详见 [docs/provenance/BASELINE.md](docs/provenance/BASELINE.md)）
- 代理核心：Xray-core `v1.260327.1-0.20261109052709-676eaf66f8f0`（对应上游发布 `v26.11.9`），升级流程见 [docs/XRAY_CORE_TRACKING.md](docs/XRAY_CORE_TRACKING.md)
- 许可证：MPL-2.0（继承自 XrayR 与 Xray-core，见 [LICENSE](LICENSE)）
- 仓库：https://github.com/Jlz0/XrayX

## 功能定位：框架层，不是核心层

| 层 | 是否 XrayX 的工作范围 | v1.0.0 的处理 |
| --- | --- | --- |
| 面板后端框架层（API 适配、配置同步、运行时生命周期、热重载、多面板/多节点、流量上报、限速与规则） | **是** | 本项目全部优化集中在这一层 |
| 代理核心层（协议实现、传输性能、底层加密与安全修复） | **否**（由 Xray-core 提供） | 只做版本跟进：记录绑定版本、订阅安全更新、按流程升级 |

明确这条边界的原因：框架层的缺陷表现为「配置不上、流量丢、进程崩、节点假死」，核心层的缺陷表现为「协议不安全、性能不足」。
两者风险与工作量完全不同，混在一起谈会失焦。XrayX v1.0.0 的所有改动都落在框架层，
唯一与核心层相关的动作是**版本可追溯与安全跟进机制**。

## v1.0.0 做了什么

完整清单见 [docs/BUGFIXES.md](docs/BUGFIXES.md)、[docs/QUALITY.md](docs/QUALITY.md) 与 [docs/OPTIMIZATION.md](docs/OPTIMIZATION.md)，摘要：

- **运行时生命周期重做**：配置先校验后生效；节点 apply 先构建、后替换、失败回滚；热重载失败保留旧配置。
- **面板不可达不再杀进程**：错误被区分为「致命」与「可重试」，可重试的节点进入指数退避重试队列。
- **并发安全**：节点状态、用户列表、限流器与规则表加锁并改为快照读取，消除数据竞争与 map 并发写 panic。
- **崩溃修复**：TLS 节点缺少 `CertConfig`、dispatcher 无 inbound 会话、限流器缺少源 IP 等多个 nil 解引用。
- **可观测性**：结构化字段日志（panel/node/tag/uid）、版本启动横幅（含 Xray-core 版本）、敏感信息不再落日志。
- **配置兼容**：XrayR 的 `config.yml` 原样可用；新增字段全部可选（`Log.Format`、`Retry`、`Observability`）。
- **可观测端点（可选）**：`Observability.Listen` 打开后提供 `/healthz`、`/readyz`、`/metrics` 与
  `/status`（含 XrayX 版本、所链接的 Xray-core 版本、每个节点的 `running/pending/failed` 状态与重试次数）。

## 快速开始

一键安装（下载 release 资产、校验 SHA-256、装到 `/usr/local/bin/XrayX`）：

```bash
curl -fsSL https://raw.githubusercontent.com/Jlz0/XrayX/main/scripts/install.sh | sh
# 指定版本 / 目录：
VERSION=v1.0.0 INSTALL_DIR=$HOME/.local/bin sh scripts/install.sh
# 只解析当前平台会用到哪个资产（不下载）：
sh scripts/install.sh --print-asset
```

平台 → 资产映射（已对照 v1.0.0 的 22 个发布资产逐一验证）：

| `uname -s` / `uname -m` | 资产 |
| --- | --- |
| Linux x86_64 / i686 | `XrayX-linux-64` / `-32` |
| Linux aarch64 / armv7l / armv6l / armv5tel / armv8l | `-arm64-v8a` / `-arm32-v7a` / `-arm32-v6` / `-arm32-v5` / `-arm32-v7a` |
| Linux riscv64 / s390x / ppc64le | `-riscv64` / `-s390x` / `-ppc64le` |
| Linux mips / mipsel / mips64 / mips64el | `-mips32` / `-mips32le` / `-mips64` / `-mips64le` |
| Darwin x86_64 / arm64 | `XrayX-macos-64` / `-arm64-v8a` |
| FreeBSD amd64 / i386 / arm64 / armv7 | `-freebsd-64` / `-32` / `-arm64-v8a` / `-arm32-v7a` |
| OpenBSD amd64 | `XrayX-openbsd-64` |

脚本只在 Linux/macOS/FreeBSD/OpenBSD 上工作；**Windows 请直接下载 `XrayX-windows-64.zip`（或 `-32.zip`）解压使用**，脚本会明确提示而不是报 "unsupported"。

手工安装：

```bash
# 1. 准备配置
cp release/config/config.yml.example config.yml
$EDITOR config.yml          # 至少要改 ApiHost / ApiKey / NodeID

# 2. 准备资产（geoip.dat / geosite.dat，可从 release 产物中取）
#    运行时通过 XRAY_LOCATION_ASSET 指向配置目录

# 3. 启动
./XrayX --config ./config.yml
```

查看版本（会同时打印所绑定的 Xray-core 版本）：

```bash
./XrayX version
```

### 从源码构建

```bash
go build -trimpath -ldflags "-s -w \
  -X github.com/Jlz0/XrayX/internal/version.Version=v1.0.0 \
  -X github.com/Jlz0/XrayX/internal/version.Commit=$(git rev-parse --short HEAD) \
  -X github.com/Jlz0/XrayX/internal/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o XrayX .
```

Go 版本以 `go.mod` 为准。CI 会检查 `gofmt`、`go vet`、`go test -race`、`go mod tidy`，以及旧品牌/旧 module path 是否残留。

可选的状态端点（在 `config.yml` 中打开）：

```yaml
Observability:
  Listen: 127.0.0.1:8081   # 留空即不监听
  Path: /status
```

```bash
curl -s 127.0.0.1:8081/healthz    # {"status":"ok"}
curl -s 127.0.0.1:8081/readyz     # 有节点 running 时 200，否则 503
curl -s 127.0.0.1:8081/status     # 版本 / Xray-core 版本 / 每节点状态
curl -s 127.0.0.1:8081/metrics    # Prometheus 文本
```

### Docker

```bash
docker run -d --name xrayx --network host \
  -v $PWD:/etc/XrayX \
  ghcr.io/jlz0/xrayx:1.0.0
```

镜像名：`ghcr.io/jlz0/xrayx`；容器内配置目录 `/etc/XrayX`，二进制名 `XrayX`。

## 配置兼容性

- XrayR v0.9.x 的 `config.yml` **可直接使用**，不需要任何改动。
- 新增字段全部可选：
  - `Log.Format`：`text`（默认）/ `json`；
  - `Retry.InitialInterval` / `Retry.MaxInterval`：面板不可达时的退避区间（秒，默认 5 / 300）。
- 不兼容变更：无。若后续版本引入不兼容变更，会在 `CHANGELOG.md` 的 “Upgrade notes” 标注并给出迁移步骤。
- 迁移说明见 [docs/MIGRATION.md](docs/MIGRATION.md)。

## 版本策略

- XrayX 使用自己的语义化版本（从 `v1.0.0` 起），**不沿用** XrayR 的 `0.9.x`。
- `v1.x` 系列保持配置与命令行兼容；破坏性变更进入 `v2.0.0`。
- 每次发布记录三件事：XrayX 版本、XrayR 基线 commit、Xray-core 版本（`CHANGELOG.md` + `XrayX version`）。

## Xray-core 安全跟进

XrayX 不跟踪已废弃的 XrayR 上游，但**必须**跟住 Xray-core 的安全更新：

1. 当前绑定版本写在 `go.mod`，并在启动横幅与 `XrayX version` 中可见；
2. Dependabot 对 `github.com/xtls/xray-core` 提 PR，每周还有一次 `Xray-core follow-up` 工作流比对上游最新 release 并开 issue；
3. 升级动作、验证步骤与 changelog 标注规则见 [docs/XRAY_CORE_TRACKING.md](docs/XRAY_CORE_TRACKING.md)。

## 文档

| 文档 | 内容 |
| --- | --- |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | 目录结构、模块划分、运行时边界与 apply 不变量 |
| [docs/OPTIMIZATION.md](docs/OPTIMIZATION.md) | 优化清单：参考来源、改动范围、风险与回滚 |
| [docs/CLEANUP.md](docs/CLEANUP.md) | 代码清理清单：删除内容、理由、引用检查、待确认项 |
| [docs/BUGFIXES.md](docs/BUGFIXES.md) | Bug 修复清单：现象、根因、修复、影响、验证 |
| [docs/QUALITY.md](docs/QUALITY.md) | 代码质量改进：错误处理、日志、重复逻辑、静态检查 |
| [docs/EXECUTION_PLAN.md](docs/EXECUTION_PLAN.md) | 分阶段执行计划与当前状态 |
| [docs/COMPLIANCE.md](docs/COMPLIANCE.md) | 合规检查清单：许可证、重命名覆盖、配置兼容、追溯 |
| [docs/MIGRATION.md](docs/MIGRATION.md) | 从 XrayR 迁移到 XrayX |
| [docs/PANELS.md](docs/PANELS.md) | 支持的面板类型与对接要点 |
| [docs/XRAY_CORE_TRACKING.md](docs/XRAY_CORE_TRACKING.md) | 核心版本绑定、升级 runbook、安全跟进 |
| [docs/DECISIONS.md](docs/DECISIONS.md) | 需要项目所有者确认的决策点 |
| [docs/provenance/BASELINE.md](docs/provenance/BASELINE.md) | 基线 commit 与验证方法 |

## 许可证与版权

本项目基于 XrayR（commit `dd786ef3a956ef6f9182771180d9dd126ef9fc81`）与 Xray-core（`v26.11.9`，module 版本 `v1.260327.1-0.20261109052709-676eaf66f8f0`）。

- XrayR 与 Xray-core 均以 **Mozilla Public License 2.0 (MPL-2.0)** 发布；XrayX 以同一许可证发布，许可证兼容性不因改名而改变。
- 原版权声明与 `LICENSE` 文件保留在仓库中；XrayX 的修改同样受 MPL-2.0 约束（修改过的文件需以 MPL-2.0 提供）。
- 上游品牌仅用于事实性署名与来源说明（本 README、`CHANGELOG.md`、`docs/provenance/`），不用于暗示背书。
