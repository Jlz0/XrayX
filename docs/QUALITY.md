# 代码质量改进清单（v1.0.0）

## 1. 静态检查结果

| 检查 | 基线（重命名后、改动前） | v1.0.0 | 说明 |
| --- | --- | --- | --- |
| `go build ./...` | 通过 | 通过 | — |
| `gofmt -l .` | 4 个文件不干净（`api/bunpanel/model.go`、`api/v2raysocks/model.go`、`api/v2raysocks/v2raysocks_test.go`、`service/controller/userbuilder.go`） | 0 | CI 强制 |
| `go vet ./...` | 3 类告警：`struct field xVer has json tag but is not exported`、`struct literal uses unkeyed fields`、`non-constant format string` | 0 | 三个都是真问题，已修（见 `docs/BUGFIXES.md` A-07/T-05/L-09） |
| `go test ./...` | 无法通过（12 个测试文件里有 7 个依赖真实面板，1 个会永久挂起） | 全绿 | 见第 5 节 |
| `log.Panicf` / `logger.Panic*` 残留 | 15 处（面板层、证书层、控制器层） | **0** | 运行期错误一律返回；启动期致命错误交给 `cmd` 打印并退出 |
| 旧品牌/旧 module path 残留 | 169 处 | 0（仅文档署名保留） | CI `rename-check` job |

## 2. 错误处理

| 改进 | 做法 | 覆盖范围 |
| --- | --- | --- |
| 统一分类 | `internal/errs`：`Fatal` / `Retryable` + `ClassOf`；未知错误先看是否为已知瞬时条件（`net.Error`、DNS、`context` 超时、`io.EOF`、连接错误文案） | 启动、节点 apply、面板调用 |
| 错误链 | 全部改为 `fmt.Errorf("...: %w", err)`；仅保留三个哨兵字符串（`NodeNotModified`/`UserNotModified`/`RuleNotModified`）的错误文案，因为 controller 用 `err.Error()` 精确比较（见 `docs/BUGFIXES.md` A 节说明） | api/、panel/、service/、common/ |
| 可诊断错误 | 面板层错误包含「请求 URL（已脱敏）+ 状态码 + 响应摘要（截断 256 字符，密钥打码）」；配置层错误包含文件路径与用途 | api/、panel/ |
| 不吞错 | 审计出的 12 处 `_ =err`/`b, _ :=`/未检查 `Unmarshal` 全部改为检查并包装 | api/、common/、app/ |
| 致命 vs 可重试 | 面板不可达/超时/DNS → 可重试（挂起节点进入退避队列）；节点类型不支持、缺证书、端口 0、配置构建失败 → 致命 | panel/、service/ |
| 聚合关闭 | `Panel.closeLocked`/`Controller.Close` 逐个关闭并记录错误，不再因单个 `Close` 失败中断整体退出 | panel/、service/ |

## 3. 日志

| 改进 | 做法 |
| --- | --- |
| 结构化字段 | 统一使用 `component`、`panel_type`、`panel_host`、`node_id`、`node_index`、`tag`、`uid`、`attempt`。示例：`level=warning msg="panel is unreachable, node queued for retry" component=panel node_id=41 node_index=0 panel_host=… panel_type=SSpanel` |
| 关键路径可定位 | 配置拉取（含重试次数）、apply（旧 tag → 新 tag、端口、类型）、上报（用户数、首个用户 uid/up/down）、限速（用户 tag、限速值、解除时间）、证书续期（域名） |
| 级别语义 | `error`=需人工介入；`warn`=已自动处理（重试/回滚/跳过坏用户）；`info`=状态迁移；`debug`=每轮细节（流量计数、限速剩余时间、常量删除） |
| 去噪 | 删除每轮无条件打印的 `"Limited users:"`、`"Traffic counted"`（降为 debug）、空的 `fmt.Println`；配置未变化时不重启 |
| 敏感信息 | 新增 `internal/logging.RedactSecret`/`RedactMap`；面板层新增 `api.RedactSecrets`/`SanitizeBody`/`RedactError`，实测日志由 `?key=123&muKey=123` 变为 `?key=***&muKey=***`；用户密码、UUID、证书私钥不再出现在日志/错误里 |
| 格式可选 | 新增 `Log.Format: text|json`（`JSONFormatter`，字段名 `ts/level/msg`） |
| 启动横幅 | 无论日志级别如何，`stdout` 打印 `XrayX v1.0.0` + `Xray-core: v1.251015.0` + commit/builddate/go/platform |
| 重载可见性 | `configuration file changed, queuing reload` → `configuration applied` / `reload rejected, keeping the running configuration: …` |

## 4. 重复逻辑收敛

| 重复点 | 收敛结果 |
| --- | --- |
| `tag|email|uid` 拼接/解析（limiter 4 处、rule 1 处） | `common/limiter/key.go`：`BuildUserKey`/`ParseUserKey`/`ParseUserKeyUID` |
| dispatcher 的 sniffing 分支（`Dispatch` / `DispatchLink` 各 25 行） | `dispatchWithSniffing` |
| 上行/下行计数器注册块 | `userCounter()` |
| 规则列表比较（`reflect.DeepEqual` 深走 regexp 内部） | `sameRuleList`（长度 + ID + pattern 指针） |
| 7 份 `readLocalRuleList` | `api.LoadLocalRuleList`（−230 行） |
| 6 份 resty 初始化 + `parseResponse` 校验 + `assembleURL` | `api.NewHTTPClient` / `CheckHTTPResponse` / `AssembleURL`（−250 行） |
| 27 处 `SpeedLimit` 换算 | `api.EffectiveSpeedLimit(Uint)` |
| 6 处面板规则 `MustCompile` | `api.AppendDetectRule`/`NewDetectRule` |
| pmpanel 5 份类型映射、proxypanel 7 份 URL 拼接、v2raysocks 3 份 `inbounds[0]`、sspanel 3 份 `split` 下标 | 各包内单一辅助函数 |
| panel 启动路径的 `switch PanelType` | `panel/panels.go` 注册表 + 归一化 |
| `loadCore` 里 4 段「读文件→Unmarshal→报错」 | `readJSONFile`（顺带修掉复制粘贴的错路径） |
| mydispatcher 里 `getCertConfig`、`Writer.w`、重复 `CanSpliceCopy` | 删除 |

净效果：适配器层减少约 660 行重复代码，替换为约 380 行带注释的公共实现。

## 5. 测试

| 指标 | 基线 | v1.0.0 |
| --- | --- | --- |
| 测试文件 | 12 | 31 |
| `Test` 函数 | 20（其中 7 个依赖真实面板、1 个会挂死） | 161 |
| 离线可跑 | 约 5 个 | 全部（依赖面板的 7 组用 `XRAYX_PANEL_INTEGRATION=1` 门控） |

新增覆盖的关键行为：

- 错误分类（`internal/errs`：显式标记、超时、refused、DNS、包装保链）；
- 版本事实（横幅包含 Xray-core 版本、不返回空串）；
- 配置默认值/校验（11 个拒绝用例 + 1 个「XrayR 原样配置必须通过」用例）；
- `cmd` 配置路径解析（Windows 路径、目录、缺失文件、`.example` 后缀、环境变量不被覆盖）；
- 控制器生命周期（Start 后 inbound 存在、Close 后移除且幂等、二次 Start 幂等、端口 0 致命、
  不支持节点致命、TLS 缺证书致命、面板不可达可重试、用户计数计数器注册）；
- `InboundBuilder` TLS 分支（file 模式真实自签证书、缺 CertConfig 报错）；
- dispatcher（无 inbound 会话不 panic、无效目标返回错误、`Close` 幂等、fakedns 无 core 不 panic）；
- limiter（设备上限并发、`UpdateInboundLimiter`、`RateWriter` 分片、`Close` 幂等）；
- rule（nil pattern 过滤、并发累加不丢）；
- 面板层（HTTP 400/HTML/`data:null`/截断 server 串/规则空行/密钥脱敏/错误链）；\n- 观测端点（健康/就绪/状态/指标、空监听、绑定冲突、`Close` 幂等）与面板状态模型（节点状态迁移、\n  状态文档里的凭据掩码与截断、`Observability` 配置校验）。

**未执行**：`go test -race` —— 本机没有 C 工具链（`cgo: C compiler "gcc" not found`），
`-race` 需要 cgo。并发路径因此用「有锁设计 + 20 次重复压测 + 竞态审查」替代；
CI（`.github/workflows/ci.yml`）在 Linux runner 上执行 `go test ./... -race`，作为合并门禁。

## 6. 可审查性与可回滚性

- 改动按包隔离：`api/`、`common/`、`app/mydispatcher/`、`panel/`、`service/controller/`、`cmd/`、`internal/`，
  每个包可单独 revert；
- 行为变更只有三处，全部在文档中显式列出（见 `docs/OPTIMIZATION.md` 的「行为变更」）：
  POST 不再自动重试、`SpeedLimit` 在 gov2panel/bunpanel 生效、配置校验更严格；
- 配置兼容性未被破坏（`docs/COMPLIANCE.md` 第 3 节 + `TestParseConfigFileKeepsXrayRConfigWorking`）。

## 7. CI 门禁（`.github/workflows/ci.yml`）

1. `gofmt -l` 必须为空；
2. `go mod tidy` 后 `go.mod`/`go.sum` 不得有 diff（保证 module path 与依赖一致）；
3. `go build ./...`；
4. `go vet ./...`；
5. `go test ./... -race`；
6. `rename-check`：`sh scripts/check-rename.sh`（用 `git grep` + pathspec，只扫已跟踪的
   源码/构建/配置；README、CHANGELOG、docs 的署名不受限制），外加 `go.mod` 首行必须是
   `module github.com/Jlz0/XrayX`。
7. `Test` 失败时会把首个失败包/用例写成 check annotation，并上传 `test.log` 工件，避免只有
   一大段折叠日志可看。
8. `internal/ciyaml` 测试用严格 YAML 解码器解析 `.github/workflows/*`：重复映射键（GitHub 会
   静默判为非法 workflow，表现为「0 个 job 的启动失败」）在本地就会失败。
