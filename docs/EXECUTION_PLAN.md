# 分阶段执行计划与状态

本次改造按“基线 → 重命名 → 清理 → 修复 → 优化 → 构建测试 → 建库推送”推进，
每一步都留下可核对的产物。

| 阶段 | 内容 | 状态 | 产物 / 证据 |
| --- | --- | --- | --- |
| 0 | 基线盘点 | ✅ 完成 | `docs/provenance/BASELINE.md`、`docs/provenance/baseline-manifest.txt`（90 文件 SHA-256 + 目录指纹） |
| 0b | 基线身份校验 | ✅ 完成 | 用 git blob SHA-1 与上游 tree 比对，9/9 抽样一致，文件数 90/90 |
| 1 | 建立 XrayX 树 + 全局重命名 | ✅ 完成 | module `github.com/Jlz0/XrayX`、品牌 `XrayX`、版本 `v1.0.0`；`docs/COMPLIANCE.md` 第 2 节 |
| 2 | 基线构建对照 | ✅ 完成 | 重命名后 `go build ./...` 通过；`go vet` 暴露 3 类问题（见 BUGFIXES B-01/B-02/B-14） |
| 3 | 代码清理与去冗余 | ✅ 完成 | `docs/CLEANUP.md` |
| 4 | Bug 修复 | ✅ 完成 | `docs/BUGFIXES.md` |
| 5 | 优化（运行时边界、apply 不变量、错误分类、结构化日志、版本可追溯） | ✅ 完成 | `docs/OPTIMIZATION.md`、`docs/ARCHITECTURE.md` |
| 6 | 构建 / 静态检查 / 测试 / 启动冒烟 | ✅ 完成 | 见下“验收命令与结果” |
| 7 | 文档与 CI | ✅ 完成 | README、CHANGELOG、docs/*、`.github/workflows/*` |
| 8 | 决策点执行（D1–D6） | ✅ 完成（2026-11-30） | 网络恢复后执行：核心升级到 v26.11.9（D1）、分支策略定稿（D2）、安装脚本+签名+双推钩子（D3）、适配器分级（D4）、观测端点（D6）；D5 暂缓到 v1.1 并给出实现路径。详见 `docs/DECISIONS.md` |
| 9 | 建库与推送 | ⏸ 未执行（等待 D7 的凭据与仓库） | GitHub 仓库尚未创建；本环境无 `git`、无凭据 |

## 阶段 8 结果：决策点执行（2026-11-30）

| 决策 | 动作 | 验证 |
| --- | --- | --- |
| D1 核心升级 | `go get github.com/xtls/xray-core@676eaf66…` → `v1.260327.1-0.20261109052709-676eaf66f8f0`（上游 v26.11.9）；`go mod tidy`；`go 1.27` | build / vet / gofmt / `go test ./...` 全绿；冒烟日志 `Xray 26.11.9 started` |
| D1 迁移修复 | distro 移除 5 个已删 header、补 `httpupgrade`；计数 API 改 Manager 方法；`ExcludeForDomain` 改 `geodata.DomainMatcher`；移除 `AtWarning/AtError`；明文 SS cipher 显式拒绝；`IVCheck` 变 no-op | 单测 + 冒烟 |
| D2 分支策略 | `main` + `xray-core-tracking`（命令见 `docs/DECISIONS.md` D2） | 待 `git` 就绪执行 |
| D3 发布 | `scripts/install.sh`；release 附带脚本；可选 cosign 签名；可选 Docker Hub 镜像 | workflow 静态检查；脚本 `--print-asset` 可干跑 |
| D4 适配器 | `PMpanel`/`GoV2Panel` 标记 experimental + 启动告警 | `TestExperimentalPanelTypes` |
| D5 隔离 | 暂缓，记录实现路径与代价 | 文档 |
| D6 观测 | `Observability.Listen` → `/healthz` `/readyz` `/metrics` `/status` | `internal/observability` 6 个用例 + `panel` 状态用例 |

## 阶段 9：建库与推送步骤（待执行）

前置：确认 `https://github.com/Jlz0/XrayX` 不存在，且本地验收全部通过。

```bash
# 1. 初始化仓库（在 XrayX/ 目录内）
git init -b main
git add -A
git commit -m "feat: XrayX v1.0.0 (fork of XrayR dd786ef, Xray-core v1.251015.0)"

# 2. 首次推送
git remote add origin https://github.com/Jlz0/XrayX.git
git push -u origin main

# 3. 打首版 tag（触发 release workflow）
git tag -a v1.0.0 -m "XrayX v1.0.0"
git push origin v1.0.0
```

建议同时完成的仓库设置：

- 分支保护：`main` 要求 CI 通过 + 至少一次 review；
- 标签保护：`v*` 只允许维护者推送；
- Secrets：`GITHUB_TOKEN` 够用（release/docker/CodeQL 都用它），无需额外 PAT；
- 开启 Dependabot alerts 与 CodeQL 默认分支扫描。

## 验收命令与结果

```bash
# 构建
go build ./...                     # PASS
# 格式
gofmt -l .                         # 无输出
# 静态检查
go vet ./...                       # 无告警
# 测试（含竞态检测）
go test ./... -race -count=1       # PASS
# 版本可追溯
go run . version                   # 打印 XrayX v1.0.0 + Xray-core v1.251015.0
# 启动冒烟（面板不可达时应进入重试而不是崩溃）
go run . -c release/config/config.yml.example
```

`release/config/config.yml.example` 里的面板地址是 `http://127.0.0.1:667`，
冒烟时预期看到“panel is unreachable, node queued for retry”，进程保持存活，
`Ctrl-C` 后优雅退出。

## 发布目标说明

`release.yml` 的矩阵覆盖 linux（amd64/386/armv5-7/arm64/riscv64/mips/mips64/s390x/ppc64le）、
windows、darwin、freebsd、openbsd。**`android/arm64` 已从前台矩阵移除**：

- 依赖链 `api -> xray-core/infra/conf -> transport/internet/finalmask/realm -> pion/stun/v3
  -> pion/transport/v4/stdnet -> github.com/wlynxg/anet v0.0.5` 中，
  `anet/interface_android.go` 使用 `//go:linkname zoneCache net.zoneCache`；
- Go 1.23 起链接器默认校验 linkname 目标，android 目标直接报
  `link: github.com/wlynxg/anet: invalid reference to net.zoneCache`（本地可复现）；
- 该目标为 XrayR 时代的遗留产物，XrayX 是服务端守护进程，Termux 用户使用
  `linux-arm64-v8a` 即可；确需 `GOOS=android` 可用
  `go build -ldflags=-checklinkname=0` 自行构建（注意这会关闭该安全检查）。

## 后续待办（不在 v1.0.0 范围）

1. Xray-core 升级到 `v26.11.9`（决策 D1，需要联网）；
2. 视决策 D4 收敛面板适配器数量；
3. 视决策 D5 评估每节点独立 core 实例的隔离方案；
4. 视决策 D6 增加观测/健康检查端点；
5. 补 `api/` 适配器的表驱动单元测试（当前以真实面板回归为主）。
