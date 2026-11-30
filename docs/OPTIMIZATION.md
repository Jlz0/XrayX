# 优化清单（v1.0.0）

每条优化都给出：参考来源（哪个项目的哪个设计）、改了什么、改动范围、预期收益、风险、回滚方式。
优化**全部落在面板后端框架层**；代理核心层不做改动，只做版本跟进（见 `docs/XRAY_CORE_TRACKING.md`）。

## 行为变更（3 处，升级前需知悉）

| 变更 | 旧行为 | 新行为 | 理由 |
| --- | --- | --- | --- |
| POST 不再自动重试 | 流量/在线/违规上报在 5xx 或传输错误时被 resty 重放 3 次 | 只重试幂等方法（GET/HEAD/OPTIONS/TRACE），429 例外 | 重放 POST 会让面板把同一批流量记多次 |
| gov2panel / bunpanel 的 `SpeedLimit` 生效 | 配置了也被忽略（漏赋值） | 按配置换算为节点限速 | 配置项本意如此；若想维持旧行为可删除对应赋值 |
| plaintext Shadowsocks（`none`/`plain`）被拒绝 | 可作为 SS 加密方式使用 | 用户构建阶段报错并跳过该用户 | 上游 Xray-core 已移除 `CipherType_NONE`，明文加密本来就不应存在 |
| `ControllerConfig.DisableIVCheck` 变 no-op | 可关闭 SS 的 IV 重放检查 | 配置仍被解析但不再有作用 | 上游移除了该开关，重放保护不再可选 |
| 配置校验更严格 | 错误配置拖到运行时才炸 | 启动/重载前拒绝（面板类型、必填项、重复节点、非法 ListenIP、Retry 上下界） | 早失败优于半启动 |

---

## O-01 版本可追溯：XrayX 版本 + 所链接的 Xray-core 版本

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core `core.VersionStatement()` + Go `debug.ReadBuildInfo`（模块构建信息） |
| 改了什么 | 新增 `internal/version`：`Version/Commit/BuildDate` 由 ldflags 注入；`XrayCoreVersion()` 从 build info 读取 `github.com/xtls/xray-core` 的模块版本；启动横幅与 `XrayX version` 都打印它 |
| 改动范围 | 新增 `internal/version/`；`cmd/version.go`；`cmd/root.go` 启动横幅；Dockerfile 与 release workflow 注入 ldflags |
| 预期收益 | 「线上这台跑的是哪个 core」不再需要翻 `go.mod` 或问部署人；安全跟进有了运行时依据；release 产物自带版本指纹 |
| 风险 | 低（只读） |
| 回滚 | 删除 `internal/version`，恢复 `cmd/version.go` 常量 |

## O-02 错误分类：致命 vs 可重试

| 项 | 内容 |
| --- | --- |
| 参考来源 | XrayRP 的「运行时边界划分」与 apply 不变量；Xray-core 的 `common/errors`（带类型的错误语义） |
| 改了什么 | 新增 `internal/errs`：`Fatal`/`Retryable` 显式标记 + `ClassOf` 对未知错误做瞬时条件识别；controller/panel 在边界处标注 |
| 改动范围 | `internal/errs/`、`panel/panel.go`、`service/controller/controller.go`、`runtime.go` |
| 预期收益 | 面板短暂故障不再导致整机节点全掉；配置错误立即暴露且有修复提示 |
| 风险 | 中：分类过宽会把真错误当可重试（表现为反复 warn）；已通过「端点：哪些错误必须是 fatal」的单测锁定 |
| 回滚 | 把 `Panel.startLocked` 的 retryable 分支改为直接返回错误 |

## O-03 节点 apply 事务化（构建 → 替换 → 回滚）

| 项 | 内容 |
| --- | --- |
| 参考来源 | XrayRP 的 apply 不变量（配置完全构建后才生效）；参照 Xray-core「handler 生命周期由 manager 统一管理」的思路 |
| 改了什么 | 新增 `service/controller/runtime.go`：`nodePlan` 描述一个节点全部 handler；`buildNodePlan`（纯构建，无副作用）→ `applyPlan`（移除旧 plan → 添加新 plan）→ 失败则撤销已添加部分并重新应用旧 plan |
| 改动范围 | `service/controller/runtime.go`（新增）、`controller.go`（节点变更路径） |
| 预期收益 | 面板下发错误配置时节点继续用旧配置服务；不再出现「删了旧的、新的没起来」的空窗；SS-Plugin 的第二个 tag 不再残留 |
| 风险 | 中：apply 顺序（先删后加）受端口独占约束，无法做到零中断；已通过回滚兜底 |
| 回滚 | 恢复 `controller.go` 中「先 removeOldTag 再 addNewTag」的写法 |

## O-04 状态快照：读取者永远看到完整状态

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core `atomicValue`/`RWMutex` 的发布-读取风格；XrayRP 对「apply 成功才生效」的强调 |
| 改了什么 | `nodeInfo/userList/tag/plan` 由 `stateMu` 保护，整组替换、`snapshot()` 返回副本；apply 由 `applyMu` 串行；生命周期由 `lifeMu` 串行 |
| 改动范围 | `service/controller/controller.go` |
| 预期收益 | 消除数据竞争；不会出现「新 tag + 旧 plan」的错配；监控协程与 apply 互不撕裂 |
| 风险 | 低（只增加锁，不改语义） |
| 回滚 | 恢复无锁字段访问（不建议） |

## O-05 面板不可达 → 退避重试队列

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的连接重试/退避实践；XrayRP 对面板暂时不可达的处理 |
| 改了什么 | `Panel` 维护 `pending` 队列，单 worker 指数退避（`Retry.InitialInterval`→`Retry.MaxInterval`）；成功则挂到 `Service` 列表，致命错误则放弃并 error 记录；`Close` 通过 `stopCh` 停止 worker |
| 改动范围 | `panel/panel.go`、`panel/config.go`（可选 `Retry` 块） |
| 预期收益 | 面板滚动升级/短时网络抖动不再造成节点离线；重试可控且有上限 |
| 风险 | 中：worker 内调用 `controller.Start`（有网络 I/O），已通过锁外快照 + 单 worker 避免长时间持锁 |
| 回滚 | 删除 retry 分支，恢复「面板失败即致命」 |

## O-06 热重载：目录级监听 + 去抖 + 串行 apply + 校验先行

| 项 | 内容 |
| --- | --- |
| 参考来源 | XrayR 原有 `WatchConfig`（继承）+ 通用运维实践（原子替换文件、ConfigMap 符号链接切换） |
| 改了什么 | 用 `fsnotify` 监听配置目录（识别 rename/symlink 切换）、同一文件判定（`os.SameFile`）、去抖后由单 worker 串行 apply；配置先解析进**新结构**再校验；`Apply` 失败回滚旧配置；未变化则跳过 |
| 改动范围 | `cmd/root.go`、`panel/panel.go`（`Apply`）、`panel/config.go`（`equalTo`/`Validate`） |
| 预期收益 | 半写入文件不会触发重启；删除的节点不会「幽灵残留」；失败不影响在跑的实例 |
| 风险 | 中：重载会短暂中断（先关后开）；已在日志中明确 `applying new configuration` / `configuration applied` |
| 回滚 | 恢复 viper `WatchConfig` 单回调写法 |

## O-07 面板适配器注册表

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的 `common.RegisterConfig` 注册式设计（配置类型自注册，启动路径不写死分支） |
| 改了什么 | `panel/panels.go`：`panelAdapters` 表（canonical name + 别名 + 构造函数）+ `NormalizePanelType` + `SupportedPanelTypes`；`panel.go` 只查表 |
| 改动范围 | `panel/panels.go`（新增）、`panel/panel.go` |
| 预期收益 | 新增面板不再改启动路径；错误信息自动列出支持列表；大小写/别名容错 |
| 风险 | 低 |
| 回滚 | 恢复 switch |

## O-08 面板层公共 HTTP 客户端 + 幂等重试 + 脱敏

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的「公共传输封装」思路；resty 官方推荐的重试条件写法 |
| 改了什么 | `api/httpclient.go`：`NewHTTPClient`（超时、重试、脱敏 logger）、`CheckHTTPResponse`、`AssembleURL`、`RedactSecrets`/`SanitizeBody`/`RedactError`；`api/helpers.go`：`EffectiveSpeedLimit`、`LoadLocalRuleList`、`AppendDetectRule` |
| 改动范围 | `api/`（新增 2 文件，7 个适配器改为调用） |
| 预期收益 | 减少约 660 行重复代码；POST 不再重复上报；密钥不再进日志；超时/重试语义统一 |
| 风险 | 中：重试策略变化影响上报语义（已列为行为变更） |
| 回滚 | 各适配器恢复原 `parseResponse`/`readLocalRuleList`；`httpclient.go`/`helpers.go` 可整体删除 |

## O-09 限流器原子记账与资源释放

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 对并发 map 的处理方式（内部锁 + 快照） |
| 改了什么 | `onlineDevices{mu, ips}` 原子「检查+插入」；全局计数 RMW 串行化并同步写缓存；`cleanupInterval=0` 去掉 janitor goroutine；`InboundInfo.close()`/`Limiter.Close()` 幂等释放 redis client |
| 改动范围 | `common/limiter/` |
| 预期收益 | 设备上限不再被并发绕过；inbound 重载不再泄漏 goroutine/连接 |
| 风险 | 中：全局限制路径每次连接多一次同步写缓存（仅在 `Enable` 时） |
| 回滚 | 恢复 `sync.Map` 版本 |

## O-10 dispatcher 健壮性

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 官方 `dispatcher` 的实现（判空与错误返回风格） |
| 改了什么 | 无 inbound 会话/无源 IP/无 routing context 时不再 panic；`Dispatch` 无效目标返回 error；sniffing 分支抽取复用并安全断言 `*pipe.Reader`；`Close` 释放 limiter |
| 改动范围 | `app/mydispatcher/` |
| 预期收益 | 消除可被单个异常连接触发的进程级崩溃 |
| 风险 | 低 |
| 回滚 | 逐项恢复（每项独立） |

## O-12 可观测端点（决策 D6）

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的 `stats`/`metrics` 可观测思路；Kubernetes 探针约定（liveness vs readiness） |
| 改了什么 | `internal/observability`：零依赖 HTTP 端点，`/healthz`（存活）、`/readyz`（至少一个节点 running 才 200）、`/metrics`（Prometheus 文本：build_info、uptime、按状态计数的节点数）、可配置的 JSON `/status`（版本、Xray-core 版本、每节点 `running/pending/failed`、重试次数、最后错误）；`panel/status.go` 用独立锁维护只读状态，避免 HTTP 协程与生命周期锁互相阻塞 |
| 改动范围 | `internal/observability/`（新增）、`panel/status.go`（新增）、`panel/panel.go`、`panel/config.go` |
| 预期收益 | 「哪个节点在等面板、等了多久、上次错在哪」不用翻日志；探针与监控有稳定接口；升级后能直接看到所链接的 core 版本 |
| 风险 | 低：默认关闭，监听地址由运维显式指定；端点只读；绑非回环地址会暴露节点身份，已在文档与配置注释中写明 |
| 回滚 | 删除 `Observability` 配置块即完全恢复原行为（代码可保留） |

## O-13 安装脚本与发布签名（决策 D3）

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的 release 资产+`.dgst` 实践；通用 install.sh 模式 |
| 改了什么 | `scripts/install.sh`（POSIX sh：平台→资产名映射、`.sha256` 校验、`INSTALL_DIR` 可配、`--print-asset` 干跑）；release 归档内附带脚本；可选 cosign 对 `.sha256` 签名（需 `COSIGN_PRIVATE_KEY`）；Docker 镜像可按需镜像到 Docker Hub（`DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN`，用 manifest 引用复制，不二次构建） |
| 改动范围 | `scripts/install.sh`、`.github/workflows/release.yml`、`.github/workflows/docker.yml` |
| 预期收益 | 安装可脚本化且校验来源；签名与双推是「配置即启用」，仓库无需额外分支 |
| 风险 | 低：所有新步骤都是可选（无 secret 时自动跳过）；脚本不改变已安装文件的权限之外的状态 |
| 回滚 | 删除脚本与对应 workflow 步骤 |

## O-14 面板适配器支持级别（决策 D4）

| 项 | 内容 |
| --- | --- |
| 参考来源 | 通用「stable / experimental」分级 |
| 改了什么 | `panel/panels.go` 为适配器增加 `experimental` 标记（当前 `PMpanel`、`GoV2Panel`），启动时每个此类节点打一条 `warn`；`docs/PANELS.md` 增加支持级别表 |
| 改动范围 | `panel/panels.go`、`panel/panel.go`、`docs/PANELS.md` |
| 预期收益 | 明确维护边界，不删除仍可能被使用的面板；使用者在日志里就能看到风险提示 |
| 风险 | 极低（仅日志） |
| 回滚 | 去掉标记或删除告警分支 |

## O-11 可观测性与发布工程

| 项 | 内容 |
| --- | --- |
| 参考来源 | Xray-core 的 release 资产校验实践（`.dgst`）；通用 CI 门禁 |
| 改了什么 | 启动横幅；`Log.Format: json`；release workflow 注入 ldflags + 生成 md5/sha1/sha256/sha512 与 `.sha256`；下载 `geoip/geosite` 时校验 sha256；Dockerfile 非 root + 多阶段 + 内置示例配置；新增 `xray-core-watch` 工作流 |
| 改动范围 | `Dockerfile`、`.github/workflows/*`、`internal/logging` |
| 预期收益 | 产物可校验、镜像不以 root 运行、核心版本落后会自动开 issue |
| 风险 | 低 |
| 回滚 | 恢复旧 workflow / Dockerfile |
