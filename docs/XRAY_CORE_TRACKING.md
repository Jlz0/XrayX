# Xray-core 版本绑定与安全跟进

XrayX 不跟踪已废弃的 XrayR 上游，但**必须**跟住 Xray-core 的安全更新：代理层的安全修复
只会通过 Xray-core 版本进入本项目的二进制。

## 当前绑定

| 项 | 值 |
| --- | --- |
| Go module | `github.com/xtls/xray-core` |
| `go.mod` 中的版本 | `v1.260327.1-0.20261109052709-676eaf66f8f0` |
| 对应上游 release | `v26.11.9`（tag commit `676eaf66f8f05d4d558ee7a74b4736623d3feeb9`，2026-11-09） |
| 绑定日期 | 2026-11-30（v1.0.0 发布前完成跟进） |
| 运行时可见性 | 启动横幅 + `XrayX version`（读取 Go build info，非手写常量） |
| `reality` 间接依赖 | 随 xray-core 的 go.mod 一同升级 |
| Go 版本要求 | `go 1.27`（随本次升级上调） |

### 本次升级覆盖的安全内容

- 上游 `v26.11.9` 的全部安全修复，其中包含 `v26.10.31` 为缓解 Linux 内核 IPv4 MPTCP
  漏洞而默认关闭 TCP 监听的 MPTCP 特性（XrayRP 0.9.11 亦跟进同一事项）。
- 升级同时带来的**行为变更**（已在 `CHANGELOG.md` 的 Upgrade notes 与
  `docs/OPTIMIZATION.md` 的「行为变更」中记录）：
  - plaintext Shadowsocks cipher（`none`/`plain`）被上游移除，XrayX 现在会拒绝这类用户并给出明确错误；
  - `ControllerConfig.DisableIVCheck` 变为 no-op（上游不再提供 IV check 开关，重放保护不再是可选项）；
  - `SniffingConfig.DestOverride` 改为按值传递，并新增 `DomainsExcluded`/`IPsExcluded`（XrayX 暂未暴露）。

### 历史（保留以便追溯）

v1.0.0 的首轮改造曾绑在 `v1.251015.0`（上游 `v25.10.15`）；当时环境无法访问 Go module
代理，升级被列为决策点 D1。网络恢复后按本文 runbook 完成升级，并记录在 `CHANGELOG.md`
的 `### Security` 段。这条记录的意义是：**滞后可以发生，但必须可见、可追溯、有 runbook。**

## 版本号不是 release tag

Xray-core 的 **release tag** 与 **Go module 版本**是两套编号，不能直接比对：

| 概念 | 形态 | 例子 |
| --- | --- | --- |
| Release tag | `vYY.MM.DD` | `v26.11.9` |
| Module 版本 | `v1.<YYMMDD>.<z>` | `v1.251015.0`（= `v25.10.15`） |
| Pseudo 版本 | `v1.<base>-0.<yyyymmddhhmmss>-<commit>` | XrayRP 用的 `v1.260327.1-0.20261031132019-a4a3dff5b20c`（= `v26.10.31`） |

升级时用 `go list -m -versions github.com/xtls/xray-core` 查看可用 module 版本；
若目标 release 尚未打 module tag，就按 XrayRP 的做法固定到该 commit 的 pseudo 版本。

## 升级 runbook

1. **确认目标**：读上游 release notes，逐条记录与安全相关的条目（CVE、缓解措施、协议校验变化）。
2. **改 `go.mod`**：
   ```bash
   go get github.com/xtls/xray-core@<module-version-or-pseudo-version>
   go mod tidy
   ```
3. **编译期兼容性**：`go build ./...`。Xray-core 偶尔会重命名包（例如 `splithttp` →
   `xhttp`、`dns.HostsLookup` 移除），需要同步修改 `cmd/distro/all/all.go`、
   `service/controller/*builder.go`、`app/mydispatcher/*`。
4. **静态与并发检查**：`gofmt -l .`、`go vet ./...`、`go test ./... -race`。
5. **行为验证**（至少）：
   - 每种节点类型各起一个（V2ray/Vmess/Vless、Trojan、Shadowsocks、Shadowsocks-Plugin）；
   - 一次热重载（改端口 → 改回）；
   - 一次流量上报周期，确认面板侧收到 up/down 且计数器归零；
   - 一次面板不可达（阻断 API 地址），确认进程存活并在恢复后重新接入。
6. **更新记录**：
   - `CHANGELOG.md` 的 `### Security` 段写明 `Xray-core <旧> -> <新>`（同时写 release tag 与 module 版本）
     以及本次跟进的上游安全条目；
   - 更新本文件“当前绑定”表；
   - 更新 `docs/provenance/BASELINE.md` 的 core 绑定行。
7. **发布**：打 tag → release workflow；release 会校验 geoip/geosite 的 sha256，任何一个
   不匹配都会失败，避免带着被篡改的资产发布。

## 自动化

| 机制 | 作用 |
| --- | --- |
| `.github/dependabot.yml` | 对 `github.com/xtls/xray-core` 与 `xtls/reality` 每日提 PR（分组为 `xray-core`），仅提 PR 不自动合并 |
| `.github/workflows/xray-core-watch.yml` | 每周一比对 `go.mod` 的 pin 与上游最新稳定 release，落后则开/复用 `xray-core` 标签的 issue，附检查清单 |
| `.github/workflows/ci.yml` | 任何 PR 都跑 build/vet/`go test -race`/gofmt/tidy |
| `XrayX version` | 任意线上节点都能回答“我现在跑的是哪个 core” |

## 记录模板（每次升级粘贴到 CHANGELOG）

```markdown
### Security

- Bumped `github.com/xtls/xray-core` from `<旧 module 版本>` (upstream `<旧 release tag>`)
  to `<新 module 版本>` (upstream `<新 release tag>`).
  Follows upstream: <安全条目/缓解措施一句话>. Verified with build/vet/test -race and a
  four-protocol smoke run; see docs/XRAY_CORE_TRACKING.md#升级-runbook.
```
