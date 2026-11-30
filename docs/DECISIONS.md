# 决策点与处理结果

2026-11-30 更新：项目所有者指示「联网后执行 D1–D6」，网络恢复（`proxy.golang.org`
与 `goproxy.cn` 均 200）后逐项执行。下方每项标注 **状态**：✅ 已执行 / ⏸ 暂缓（附理由）。

| 编号 | 主题 | 状态 | 结果 |
| --- | --- | --- | --- |
| D1 | Xray-core 升级 | ✅ 已执行 | 升到 `v1.260327.1-0.20261109052709-676eaf66f8f0`（上游 `v26.11.9`），含 `v26.10.31` 的 MPTCP 缓解 |
| D2 | 分支策略 | ✅ 已定策略 | `main` + 只读参考分支 `xray-core-tracking`；无 XrayR 上游跟踪分支（命令见文末） |
| D3 | 发布形态 | ✅ 已执行 | `scripts/install.sh` + 归档内附带；可选 cosign 签名；可选 Docker Hub 镜像 |
| D4 | 适配器收敛 | ✅ 已执行（分级而非删除） | `PMpanel`、`GoV2Panel` 标记 experimental 并在启动时告警 |
| D5 | 每节点独立 core 实例 | ⏸ 暂缓到 v1.1 | 见下方 D5 的设计与代价评估；v1.0.x 不做破坏性重构 |
| D6 | 观测/健康端点 | ✅ 已执行 | `Observability.Listen` → `/healthz`、`/readyz`、`/metrics`、`/status` |
| D7 | 建库与推送 | ⏳ 等待你提供凭据与仓库 | 见文末 D7 清单 |

## D1. Xray-core 是否立即升级到 `v26.11.9`（安全相关，优先级最高）—— ✅ 已执行

- 现状：`go.mod` 固定 `v1.251015.0`（上游 `v25.10.15`），上游最新稳定版是 `v26.11.9`。
- 阻塞原因：本机 Go module 代理不可达（`proxy.golang.org` 超时），本地模块缓存没有新版本依赖，
  替换为本地 `v26.11.9` 源码构建时卡在 `module lookup disabled by GOPROXY=off`。
- 选项：
  - **A（推荐）**：你在有网络的环境执行 `go get github.com/xtls/xray-core@<目标 module 版本> && go mod tidy`，
    然后按 `docs/XRAY_CORE_TRACKING.md#升级-runbook` 验证；我可以在线时继续收尾。
  - **B**：先发布 v1.0.0（绑定 `v1.251015.0`），把升级作为 v1.0.1 的安全版本，并让
    `xray-core-watch` 工作流持续提醒。
  - **C**：固定到某个中间版本（例如先追 `v26.10.31`，即 MPTCP 缓解版本），代价是仍需一次升级。
- 影响：直接影响代理层的安全姿态。
- **结果**：本机网络恢复后按 runbook 完成升级。module 版本
  `v1.260327.1-0.20261109052709-676eaf66f8f0`（tag commit `676eaf66…`，= 上游 `v26.11.9`）。
  迁移中修掉的 API 变更：distro 移除的 5 个 obfs header、`stats` 计数 API 改为 Manager 方法、
  `ExcludeForDomain` 改为 `geodata.DomainMatcher`、`errors.AtWarning/AtError` 移除、
  `CipherType_NONE` 与 `IVCheck` 移除、`go 1.27`。同时补注册 `httpupgrade` 传输
  （此前面板模型宣称支持但二进制未链接，属于真 bug）。验证：build/vet/gofmt/test 全绿，
  冒烟日志出现 `Xray 26.11.9 started`。

## D2. 分支策略 —— ✅ 已定（命令待仓库就绪后执行）

- 建议：`main`（XrayX 开发）+ `xray-core-tracking`（只用于对比与 cherry-pick 上游安全修复的参考分支），
  **不设** XrayR 上游跟踪分支（上游已被清空且不再维护）。
- 备选：只要 `main`，安全升级靠 Dependabot PR。
- **结果**：采用双分支；`xray-core-tracking` 在公开仓库中仅用于对比核心版本差异与 cherry-pick
  安全修复，不承载 XrayX 自身代码。创建命令（`git` 就绪后执行）：

  ```bash
  git switch -c xray-core-tracking main      # 只放核心对比材料/脚本，不放 XrayX 代码
  git push -u origin xray-core-tracking
  git switch main                            # 日常开发回到 main
  ```

## D3. 发布物形态 —— ✅ 已执行

已按以下方案实现（release workflow）：`XrayX-<platform>.zip` + `.dgst`（md5/sha1/sha256/sha512）+
`.sha256`，附 `config.yml`、`dns.json`、`route.json`、`custom_*.json`、`rulelist` 与校验过的
`geoip.dat`/`geosite.dat`。

- **结果**：
  - `scripts/install.sh` 已提供（平台→资产映射、SHA-256 校验、`INSTALL_DIR`/`VERSION`/`--print-asset`），
    并随 release 归档一起发布；
  - 签名采用 cosign：仅当仓库配置 `COSIGN_PRIVATE_KEY`/`COSIGN_PASSWORD` 时对 `.sha256` 签名，
    未配置则跳过（GPG 不再重复，避免两套签名并存）；
  - Docker Hub 采用「按需镜像」：配置 `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN` 后，
    merge 阶段把已构建的 manifest 按引用复制到 `docker.io/<user>/xrayx`，不二次构建。

## D4. 面板适配器的兼容边界 —— ✅ 已执行（分级）

- 现状：保留全部 7 个面板适配器（SSpanel/NewV2board/PMpanel/Proxypanel/V2RaySocks/GoV2Panel/BunPanel）。
- 可选：把长期无人维护的适配器（例如 `pmpanel`、`gov2panel`）标记为 `experimental` 或移出主仓库。
- **结果**：不删代码（避免破坏仍在用的部署），改为支持级别：`PMpanel`、`GoV2Panel` 标记
  `experimental`，启动时每个此类节点打一条 warn；`docs/PANELS.md` 增加级别表。
  如果确认这两个面板你都不用，下一步可整包删除（对应代码仅两处注册与两个目录）。

## D5. 是否引入更激进的运行时隔离（参考 XrayRP）—— ⏸ 暂缓到 v1.1

- 现状（已实现）：panel 校验先行、nodePlan 构建/apply/回滚分离、状态快照发布、可重试队列。
- 更进一步（未实现，代价较高）：每个节点独立 core 实例（当前是单 core 多 handler），
  以获得“单节点故障不影响其它节点”的隔离；内存与端口开销会上升。
- **结论（暂缓的理由）**：v1.0.0 已经用「nodePlan 构建/apply/回滚 + 状态快照 + 可重试队列」
  把单节点故障限制在单节点范围内；再做每节点独立 core 实例属于运行模型重构，
  会改动端口绑定、限流器归属、统计聚合与热重载语义，代价与回归面都远超一个补丁版本，
  不适合塞进 v1.0.x。
- **v1.1 的最小实现路径**（已评估可行）：
  1. 引入 `Runtime` 抽象：`singleCoreRuntime`（当前实现）与 `perNodeRuntime`（每节点一个
     `core.Instance`，各自持有 dispatcher/limiter/stats）；
  2. `Panel` 只依赖 `Runtime` 接口，节点 apply 变为「在该 runtime 内构建与替换」；
  3. 配置层新增可选 `Runtime.Mode: shared|per-node`，默认 `shared`，保持兼容；
  4. 指标增加每 runtime 的 goroutine/内存开销，用于评估收益。

## D6. 配置新字段的推进节奏 —— ✅ 已执行（可观测端点）

- 现状：v1.0.0 只加 `Log.Format` 与 `Retry.*` 两个可选块，保持对 XrayR 配置 100% 兼容。
- 可选：后续加入 `Observability`（Prometheus 指标端点）、`Health`（本地健康检查 HTTP）等，
  这些属于框架层增强，但会扩大配置面。
- **结果**：新增可选 `Observability.Listen/Path`，提供 `/healthz`、`/readyz`、`/metrics`、
  `/status`；默认关闭，绑非回环地址的风险已在配置注释与文档写明。
  健康检查与观测是同一件事的两面（探针 + 状态），因此合并实现，不再单独加 `Health` 块。

## D7. 仓库与推送 —— ⏳ 等待你提供

- `https://github.com/Jlz0/XrayX` 尚未创建；本环境没有 `git` 可执行文件，也没有 GitHub 凭据，
  所以**没有**执行任何建库/推送动作（符合“建库作为最后阶段”的要求）。
- 已准备：建库与推送步骤（`docs/EXECUTION_PLAN.md` 阶段 8）、首个提交建议信息、分支保护建议。
- 需要确认：由你创建仓库后告诉我，还是你把 `git` 装到本机后由我执行（需要你提供凭据方式）。
