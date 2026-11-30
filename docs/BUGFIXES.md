# Bug 修复清单（v1.0.0）

来源：基线（XrayR `dd786ef`）静态检查（`go build` / `go vet` / 人工审计）、构建与启动测试、
以及并发与畸形输入审计。每条都给出：现象 / 根因 / 修复 / 影响范围 / 验证方式。

优先级：**P0** = 影响构建、启动、配置解析、进程存活；**P1** = 影响稳定性、数据正确性；
**P2** = 影响可维护性与可观测性。

---

## 一、进程存活与启动（P0）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| P0-01 | 面板临时不可达时进程直接 panic 退出（`log.Panicf("Panel Start failed")`），所有节点一起掉线 | 启动路径把「面板不可达」当成致命错误，且错误没有分类 | 新增 `internal/errs` 致命/可重试分类；`Controller.Start` 把面板失败标记为可重试；`Panel` 为这类节点建退避重试队列（初始 5s→上限 300s，可配 `Retry.*`），进程继续服务已生效节点 | 启动、运行时 | 单测 `TestControllerUnreachablePanelIsRetryable`；实机冒烟：面板 refuse 后进程存活 14s+ 并输出 `panel is unreachable, node queued for retry` → 5s 后 `attempt=1` 重试 |
| P0-02 | TLS 节点缺少 `ControllerConfig.CertConfig` 时启动 panic（nil deref） | `inboundbuilder.go` 直接访问 `config.CertConfig.CertMode` | 先判 nil，返回可诊断错误 `node %s has TLS enabled but ControllerConfig.CertConfig is missing` | 所有 TLS 节点 | `TestControllerTLSWithoutCertConfigIsFatal`、`TestInboundBuilderRequiresCertConfig` |
| P0-03 | 面板返回 `port: 0`（节点未就绪/配错）时以 panic 结束 | `errors.New("server port must > 0")` 后续被 `logger.Panic` 包裹 | 分类为致命错误并带 node id 返回；由 `cmd` 打印后退出，不再 panic 堆栈 | 启动 | `TestControllerZeroPortIsFatal` |
| P0-04 | 节点类型不支持（如 `Wireguard`）时 panic | `addNewUser` 返回错误 → 调用方 `logger.Panic(err)` | 在 `buildNodePlan`/`addNewUser` 返回致命错误，`Panel` 汇总后退出并打印支持列表 | 启动 | `TestControllerInvalidNodeIsFatal` |
| P0-05 | `Panel.Config` 里 `PanelType` 拼写大小写不一致（`v2board` vs `V2board`）就 panic，且无提示 | `switch nodeConfig.PanelType` + `log.Panicf("Unsupport panel type")` | `panel/panels.go` 适配器注册表 + `NormalizePanelType`（大小写/别名归一），错误信息列出全部支持类型；配置校验阶段就拒绝 | 启动、配置 | `TestNormalizePanelType`、`TestValidateRejects/unknown panel type`、`TestParseConfigFileRejectsUnknownPanelType` |
| P0-06 | 部分启动失败后端口/handler 泄漏，随后的重载或退出卡住 | `Panel.Start` 失败路径没有回收已启动的 service/core | `startLocked` 失败统一调用 `closeLocked()`；`Close()` 幂等 | 启动、重载 | `TestControllerStartAppliesNodeAndCloseRemovesIt`（含二次 `Close`）、`TestControllerStartTwiceIsIdempotent` |
| P0-07 | `Panel.Close()` 在 `Start` 失败后调用会 nil deref（`p.Server` 为 nil） | 无条件 `p.Server.Close()` | `closeLocked` 全量判空；service 逐个 `Close` 并聚合日志 | 退出、重载 | 同上；`panel.Apply` 回滚路径实测 |
| P0-08 | 通过 `-c C:\x\config.yml` 指定 Windows 路径时，配置目录被解析成 `.`，`XRAY_LOCATION_ASSET` 指向错误目录 | 使用 `path`（仅支持 `/`）而非 `filepath` | 全量改用 `filepath`，并新增 `resolveConfigPath` 做绝对化/存在性/目录校验 | 启动、资产加载 | `TestResolveConfigPathHandlesWindowsStylePath`、`TestResolveConfigPathSetsAssetLocations` |
| P0-09 | 直接运行发行包里的 `config.yml.example` 报 `Unsupported Config Type "example"` | 只按扩展名交给 viper | 扩展名不在已知集合时按 YAML 解析（`isKnownConfigExt`） | 启动、文档示例 | `TestParseConfigFileAcceptsExampleSuffix`、`TestIsKnownConfigExt` |

## 二、配置解析与热重载（P0/P1）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| P0-10 | 热重载后已从 `config.yml` 删除的 `Nodes` 条目仍在运行（幽灵节点） | 重载时 `config.Unmarshal(panelConfig)` 复用旧结构体，viper 只覆盖出现的键 | 每次重载都解析进**全新** `panel.Config`（`parseConfigFile`），并用 `equalTo` 判断是否真的变化 | 热重载 | `TestEqualToDetectsChanges`、`TestParseConfigFileAppliesDefaultsAndValidates` |
| P0-11 | 重载期间配置文件被写入一半就触发解析，`log.Panicf` 直接杀进程 | viper `OnConfigChange` 回调里没有串行化与去抖，错误处理用 panic | 改为「目录级 fsnotify + 去抖 + 单 worker 串行 apply」；解析失败只记 error 并保留旧配置 | 热重载 | 代码路径 `watchConfig`/`reloadConfig`；`Apply` 回滚测试 |
| P0-12 | 重载失败后进程处于「旧实例已关、新实例没起来」的空窗 | `p.Close()` 后直接 `p.Start()`，失败即 panic | `Panel.Apply`：先校验新配置 → 关闭旧实例 → 启动新实例；失败则**回滚**启动旧配置，两者都失败才返回致命错误 | 热重载 | `Apply` 逻辑 + `TestControllerStartAppliesNodeAndCloseRemovesIt` 覆盖生命周期 |
| P1-13 | 重载时 `Log.Level` 改成 debug 后 `SetReportCaller` 只单向生效 | 重载回调只处理 `== "debug"` 一个分支 | `logging.Setup` 统一处理级别/格式/caller，重载也走同一入口 | 日志 | `internal/logging` + `cmd` 单测 |
| P1-14 | 配置里 `Log.Format: json` 无效（字段不存在） | 缺少可选字段 | 新增可选 `Log.Format`（text/json） | 日志 | `logging.Setup` + 手册 |
| P1-15 | 配置里没有 `Nodes` 或 `ApiHost` 为空时，错误要等到网络超时才暴露 | 缺少本地校验 | 新增 `Config.Validate()`：节点非空、`PanelType`/`ApiHost`/`NodeID`/`NodeType` 必填、`ListenIP` 合法、`(PanelType,ApiHost,NodeID)` 不重复、`Retry` 上下界合法 | 启动、重载 | `TestValidateRejects`（11 个子用例）、`TestValidateAcceptsXrayRConfigShape` |
| P1-16 | 官方示例配置里的 `CertMode: dns` 节点在无证书能力时会静默起不来 | 无明确错误 | 归入 P0-02 的可诊断错误 | TLS 节点 | 同上 |

## 三、节点 apply 与状态一致性（P1）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| P1-17 | 节点变更时「先删旧 tag、再建新 tag」，新配置构建失败后节点处于**无监听**状态 | 删除与创建没有事务边界，构建错误发生在删除之后 | 新增 `nodePlan`：先 `buildNodePlan`（纯构建，无副作用）→ `applyPlan`（移除旧→添加新）→ 失败则移除已添加部分并**重新添加旧 plan** | 节点变更 | `TestControllerStartAppliesNodeAndCloseRemovesIt`、`runtime.go` 回滚路径 |
| P1-18 | `Shadowsocks-Plugin` 变更时第二个 tag（`dokodemo-door_<tag>+1`）经常残留 | 只在 `nodeInfo.NodeType == "Shadowsocks-Plugin"` 分支里删，且 `err` 复用 | 第二个 inbound/outbound 纳入同一 `nodePlan`，按 plan 统一增删 | SS-Plugin 节点 | 代码审阅 + plan 单测覆盖 |
| P1-19 | 两个监控协程（node/user）并发读写 `nodeInfo`、`userList`、`Tag`，存在数据竞争与「新 tag + 旧 plan」错配 | 无锁共享字段 | 引入 `stateMu RWMutex`，状态整体发布、读取走 `snapshot()` 副本；apply 用 `applyMu` 串行 | 运行时 | `go test ./...`、`go vet`；控制器高频测试用例 |
| P1-20 | 节点变更后旧限流器/规则仍绑定旧 tag，新 tag 无限制 | 删除顺序与错误返回导致 limiter 未更新 | 变更成功后显式 `DeleteInboundLimiter(oldTag)` → `AddInboundLimiter(newTag)`；规则重新下发 | 限速、审计 | 代码审阅 + `syncRules` 日志 |
| P1-21 | 用户列表拉取失败时，节点变更流程直接把空列表写进状态 → 所有用户被踢 | `newUserInfo` 在错误分支被赋值为 `c.userList` 的副本但随后仍被使用 | 失败时保留旧用户快照，只记日志 | 用户同步 | `nodeInfoMonitor` 逻辑 + `TestControllerAppliesUserListWithoutTLS` |
| P1-22 | `DisableUploadTraffic: true` 时计数器永不归零，长跑后数值无界增长 | `err` 为 nil 走 else 分支但不上报也不清零 | 明确分支：不上报则清零并 debug 记录 | 流量统计 | `reportTraffic` 代码审阅 |
| P1-23 | `buildVlessUser` 使用 `c.nodeInfo.VlessFlow` 而不是本次 apply 的 nodeInfo，节点切换瞬间可能取到旧 flow | 读取共享字段而非入参 | 传入 `nodeInfo` 参数 | VLESS 节点 | `userbuilder.go` 审阅 |
| P1-24 | 用户差异比较函数逻辑绕且会漏掉重复项 | 用 map[UserInfo]byte 做「交集/并集/补集」推算 | 重写 `compareUserList`：集合差 + 去重，语义明确 | 用户同步 | `userbuilder.go` 审阅；`go vet` |

## 四、核心配置构建（P1）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| P1-25 | `SendIP` 为空（用户在 YAML 里显式写空）时 outbound 构建失败：`unable to send through:` | 无条件把空字符串塞进 `SendThrough` | 仅当 `SendIP` 非空且为合法 IP 时才设置；非法 IP 返回明确错误 | 所有节点 | `TestControllerStartAppliesNodeAndCloseRemovesIt`（测试用空 SendIP 通过） |
| P1-26 | Shadowsocks inbound 的随机密码忽略 `rand.Read` 错误 | 未检查返回值 | 检查并返回错误 | SS 节点 | `inboundbuilder.go` 审阅 |
| P1-27 | SS inbound 里 `proxySetting, _ := proxySetting.(*conf.ShadowsocksServerConfig)` 造成变量遮蔽，后续修改的是断言后的变量 | 复制粘贴后遗症 | 直接用具体类型构造，删除断言 | SS 节点 | 同上 |
| P1-28 | 读自定义 inbound 配置文件失败时，错误信息里打印的是 **outbound** 路径 | 复制粘贴用错变量 | 统一由 `readJSONFile(path, dst, what)` 生成错误，路径与用途一致 | 配置解析 | `panel.go` 审阅 |
| P1-29 | core 日志/DNS/路由/自定义 in-out 的构建失败一律 `log.Panicf`，且部分错误缺少上下文 | 没有 error 返回通道 | `loadCore` 全量改为返回 error，并附上文档链接与文件名 | 启动 | `TestParseConfigFile*/` + 冒烟 |

## 五、面板适配层（P1/P2）

> 这一层的详细根因见各适配器；编号与 `api/` 目录内的注释一致。

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| A-01 | 本地规则文件不存在时 panic（在 nil `*os.File` 上 `defer Close`）；规则文件末尾空行会生成「匹配一切」规则，全站判违规 | `defer` 写在 err 检查之前；`regexp.MustCompile("")` | 抽 `api.LoadLocalRuleList`：先判错、`TrimSpace` 跳空行、`regexp.Compile` 失败跳过并告警 | 7 个适配器 | `TestLoadLocalRuleListSkipsBlankAndInvalidLines` |
| A-02 | 面板返回畸形 `server` 字符串 → `index out of range` panic | 直接下标 `split(...)[3:5]` 等 | `splitServerConfig`/`splitExtraServerConfig` 校验段数并返回错误 | sspanel V2ray/SS-Plugin/Trojan | `TestParseV2rayNodeResponseTruncatedServerString` 等 4 例 |
| A-03 | legacy Shadowsocks 节点 `CypherMethod` 恒为空 → 节点起不来 | 方法链里 `var method string` 从未赋值 | 从同一响应的首个用户取 `Method` | sspanel 老面板 | `TestParseSSNodeResponseUsesUserCipher` |
| A-04 | 面板返回 HTTP 400 被当作成功继续解析 | 判据写成 `status > 400` | `api.CheckHTTPResponse`：`err == nil && res != nil && status < 400` | 6 个适配器 | `TestGetNodeInfoHTTP400` |
| A-05 | `Debug()` 打开后日志/错误里出现 API Key、UUID、密码明文 | resty 默认 logger 输出完整 URL/body；`string(body)` 拼进错误 | 脱敏 logger（`RedactSecrets`）+ `RedactError`（保留 `errors.Is/As` 链）+ `SanitizeBody` | 全部适配器 | `TestRedactSecrets`、`TestRedactErrorKeepsErrorChain`、`TestSanitizeBodyTruncates`；实跑日志 `key=***&muKey=***` |
| A-06 | 流量/在线/违规上报（POST）在 5xx 或网络错误时被自动重放 3 次 → 面板重复计数 | resty 默认对所有方法重试 | 只对幂等方法重试（GET/HEAD/OPTIONS/TRACE），429 例外 | 上报语义 | `api/httpclient.go` 审阅 + 日志观察 |
| A-07 | v2board REALITY 节点的 `xver` 永远解不出来（proxypanel ver 恒 0） | 字段 `xVer` 未导出，`encoding/json` 无法赋值（`go vet` 直接报出） | 导出为 `XVer json:"xver"` | v2board REALITY | `TestTlsSettingsXVerIsDecoded` |
| A-08 | `GetNodeRule` 在 `GetNodeInfo` 之前调用时 panic（`interface {} is nil, not *serverConfig`） | 盲目类型断言 | 逗号-ok，nil 时只返回本地规则 | newV2board 规则 | `TestGetNodeRuleBeforeNodeInfo` |
| A-09 | `json.Unmarshal`/`Encode` 错误被丢弃，随后用零值结构报出误导性错误 | `b, _ :=` / 未检查 | 全部检查并 `%w` 包装 | newV2board | 编译 + 用例 |
| A-10 | 面板返回 `{"ret":200,"data":null}` 时用户列表解析 nil deref panic | 指针切片 + `null` → nil | 用空切片接收 | pmpanel | `TestGetUserListNullData` |
| A-11 | 面板返回 HTML/空体（502 页面）被判成功 → controller 清空计数器 → 流量丢失 | 只检查 JSON 字段，未校验 HTTP 状态/JSON 合法性 | `gjson.Valid(body)` + 状态码校验 + nil map 兜底 | gov2panel | `TestReportUserTrafficInvalidJSON`、`TestReportUserTrafficHTTPError` |
| A-12 | 节点 `SpeedLimit` 恒为 0，配置里的全局限速被静默忽略 | `New` 漏赋值（gov2panel）/ 变量未赋值（bunpanel） | 用 `api.EffectiveSpeedLimit` 换算 | gov2panel、bunpanel | `TestNewCopiesSpeedLimit`、`TestParseNodeInfoAppliesSpeedLimit` |
| A-13 | `GetNodeInfo` 失败时把 nil 存进 `ConfigResp`，后续 `GetNodeRule` nil deref 并丢掉上一次好配置 | 先赋值后判错 | 仅成功时写缓存 | v2raysocks | `TestGetNodeRuleWithoutConfig` |
| A-14 | config 无 `inbounds` 时越界/类型断言 panic | 直接取 `[0].(map[string]interface{})` | `firstInbound` 校验 nil/空/类型/marshal | v2raysocks | `TestParseNodeResponseWithoutInbounds` |
| A-15 | `reality/ws/grpc/tcp` 设置的 `Unmarshal` 错误被吞，半初始化结构继续建 inbound | 未检查 | 逐个检查并 `%w` | bunpanel | `TestParseNodeInfoBrokenSettings` |
| A-16 | `proxypanel` 在解析里直接写共享字段 `DeviceLimit`，与两个监控协程并发 | 无同步 | `deviceLimitMu` + 访问器 | proxypanel | `TestDeviceLimitFromNode` |
| A-17 | 上报前把请求体/URL 拼进错误串，密钥泄漏 | 手写字符串 | `SanitizeBody`/`RedactError` | 全部适配器 | 同 A-05 |

## 六、限流 / 规则 / 证书 / 系统状态 / dispatcher（P1）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| L-01 | 设备上限可被并发绕过（16 并发连接放进 >N 个 IP）；上限判定 off-by-one（`len > limit`） | `*sync.Map` 无法原子「检查+插入」；判定写成 `>` | `onlineDevices{mu, ips}` + 原子 `add(ip, uid, limit)`；判定改为「新 IP 且 `len >= limit` 拒绝」 | 设备限制 | `TestDeviceLimitConcurrent`（16 并发仅 2 通过，`-count=20` 稳定） |
| L-02 | 全局（redis）设备计数偏低，限制形同虚设 | 读-改-写非原子 + 异步 `Set` | `GlobalLimit.mu` 串行化 + 同步 `Set` | 全局设备限制 | 审查 + 单测 |
| L-03 | 每个 inbound 泄漏 1 个 go-cache janitor goroutine + 1 个 redis client | `goCache.New(exp, 1m)` 必然起 janitor；client 无人 Close | `cleanupInterval=0`（惰性过期）+ `InboundInfo.close()` 幂等 + `Limiter.Close()` | 资源生命周期 | 单测幂等断言 |
| L-04 | 单次写入 > burst 时**完全不限速** | `WaitN(n>burst)` 立即报错，错误被忽略后照写 | 按 burst 分片等待，错误返回并释放 `MultiBuffer` | 限速 | `TestRateWriterChunksLargerThanBurst` |
| L-05 | 面板给出 `Pattern == nil` 的规则时 `Detect` nil deref panic | 无 nil 防护 | `UpdateRule` 过滤并告警，`Detect` 二次跳过 | 审计规则 | `TestUpdateRuleDropsNilPattern` |
| L-06 | 面板规则里的非法正则仍会让进程 panic（`regexp.MustCompile`） | 外部输入直接 MustCompile | `api.AppendDetectRule` 用 `Compile` 并跳过非法项 | 审计规则 | `TestAppendDetectRuleSkipsInvalidPattern` |
| L-07 | 证书获取失败会 panic 掉整个进程；包级 `defaultPath` 被并发覆盖 | 错误处理用 panic；全局可变状态 | 11 处 `Panicf/Panic` 改 error 返回；路径改为实例字段 | ACME | 编译 + `TestLegoClient` |
| L-08 | PEM 解析失败时 `keyBlock.Type` nil deref；`certificates[0]` 越界 | 未判 nil / 未判长度 | 判空并返回错误 | 证书加载/续期 | 审查 + 编译 |
| L-09 | `serverstatus`: `fmt.Errorf(动态串)`（ vet 报错）、err==nil 时打出 `%!s(<nil>)`、Windows 上 `disk.Usage("/")` 恒失败、容器无 `/proc` 时整链路失败 | 错误格式化与平台假设 | 用 `errors.New(strings.Join(...))`；按子系统独立降级；`diskRoot()` 适配平台；`clampPercent` 处理 NaN/越界 | 节点状态上报 | `TestServerStatus` 3 例 |
| L-10 | dispatcher 在没有 inbound 会话的上下文里 nil deref → 进程崩溃 | `session.InboundFromContext` 未判空 | `sessionInbound != nil && sessionInbound.User != nil` 才做规则检测 | 全部分流路径 | `default_test.go` |
| L-11 | 无源 IP（Source 无效/域名）时 `Source.Address.IP().String()` panic | 未校验 | `inboundSourceIP()` 返回 `""` 并跳过设备记账 | 每条连接 | `TestInboundSourceIP`（4 例） |
| L-12 | `Dispatch` 对无效目标 `panic("Dispatcher: Invalid destination.")` | 运行期用了 panic | 返回 error | 调用方 | `TestDispatchInvalidDestinationReturnsError` |
| L-13 | sniffing 路径硬断言 `outbound.Reader.(*pipe.Reader)` | 无 ok 断言 | 断言失败时回退「不嗅探直接 routedDispatch」 | sniffing | 编译 + 审查 |
| L-14 | 规则拒绝只打日志、丢掉了构造的错误对象；日志用 Sprintf 拼串 | 误用 | 改 `errors.LogWarning` 结构化字段 | 审计可观测性 | 审查 |
| L-15 | `CanSpliceCopy` 连续赋值两次（复制粘贴） | 冗余 | 保留一次并统一注释 | 连接建立 | 审查 |
| L-16 | `DefaultDispatcher.Close()` 空实现，limiter 的 redis/缓存永不释放 | 未接管资源 | 幂等 `Close()` → `Limiter.Close()` | 退出/重载 | `TestCloseIsIdempotent` |
| L-17 | 配置为 0/负时 `Timeout<=0` 使全局限制永久失败；大值溢出成负 burst | 未归零/未 clamp | `normalizeGlobalLimit`（默认 1h/5s）+ `clampBurst` | 限速健壮性 | 审查 + 单测 |

## 七、测试与工具（P2）

| 编号 | 问题现象 | 根因 | 修复方式 | 影响范围 | 验证方式 |
| --- | --- | --- | --- | --- | --- |
| T-01 | `service/controller/controller_test.go` 会永久挂住（`<-osSignals`），且依赖真实面板 → CI 无法跑 `go test` | 测试写成了手工联调脚本 | 重写为基于 `fakeAPI` + 真实 core 实例的用例（8 个），覆盖 apply/close/幂等/错误分类/TLS/端口 0 | 测试 | `go test ./service/...` |
| T-02 | 7 个适配器的 `*_test.go` 全部依赖本地面板（`localhost:8080`/`127.0.0.1:668`）→ CI 必败 | 集成测试与单元测试混在一起 | 统一加 `XRAYX_PANEL_INTEGRATION=1` 门控（默认 skip）；离线新增 34 个用例接管常规校验 | 测试 | `go test ./...` 全绿 |
| T-03 | `inboundbuilder_test.go` 的 SS 用例缺少 `CypherMethod`，构建报 `unknown cipher method` | 测试数据不全 | 补 `aes-256-gcm` | 测试 | `go test ./service/...` |
| T-04 | `mylego` 的 ACME 用例默认直连 Let's Encrypt 并向包目录写账号私钥 | 集成测试无门控 | 加 `XRAYX_ACME_INTEGRATION` 门控 | 测试副作用 | `go test ./common/mylego` |
| T-05 | `go vet` 无法通过（3 类告警）；`gofmt` 4 个文件不干净 | 历史遗留 | 全部修复；CI 增加 `gofmt`/`vet`/`tidy`/旧品牌残留检查 | 构建质量 | `go vet ./...`、`gofmt -l .` |
