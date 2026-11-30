# 架构

本文描述 XrayX v1.0.0 的目录结构、模块边界、运行时生命周期与不变量。
所有描述都以当前代码为准，改动代码时请同步修改本文。

## 分层

```
cmd/                     进程入口：flag、配置加载、日志、热重载、信号
  root.go                生命周期编排
  version.go             version 子命令
  x25519.go              REALITY 密钥工具
  distro/all/all.go      Xray-core 模块注册（构建期决定二进制包含哪些协议）
panel/                   运行时容器：一个 core 实例 + 每节点一个 controller
  config.go              配置结构、默认值、本地校验、等价比较
  panels.go              面板适配器注册表、类型归一化、支持级别
  panel.go               启动/关闭/热重载、重试队列、core 组装、状态端点生命周期
  status.go             只读状态模型（独立锁，供状态端点读取）
service/
  service.go             Service 生命周期契约
  controller/            单节点控制器
    controller.go        状态发布、node/user 监控、上报、限速
    runtime.go           节点计划（nodePlan）：构建 / apply / 回滚
    control.go           对 core 的底层操作：handler、用户、统计、限流、规则
    inboundbuilder.go    节点描述 -> Xray-core inbound 配置
    outboundbuilder.go   节点描述 -> Xray-core outbound 配置
    userbuilder.go       用户列表 -> 协议用户、用户差异比较
    config.go            单节点配置
    errors.generated.go  与 Xray-core 错误类型对接
api/                     面板适配层：一面板一包，统一实现 api.API
  api.go                 接口定义（GetNodeInfo/GetUserList/Report*/GetNodeRule/...）
  apimodel.go            跨面板共享的数据模型与 "not modified" 约定
  <panel>/               sspanel, newV2board, pmpanel, proxypanel, v2raysocks,
                         gov2panel, bunpanel
app/mydispatcher/        替换 Xray-core 默认 dispatcher，注入限速、设备限制、
                         规则检测与用户态统计
common/                  限速器、规则管理器、系统状态、ACME 证书
internal/                XrayX 自有、不对外暴露的基础设施
  version/               版本事实（含所链接的 Xray-core 版本）
  errs/                  致命/可重试错误分类
  logging/               日志级别与格式、敏感信息脱敏
  observability/         可选的只读状态端点（/healthz、/readyz、/metrics、/status）
```

边界规则：

- `api/` 只负责「面板协议 ↔ 内部模型」，不导入 `panel/`、`service/`；
- `service/controller/` 只负责「内部模型 ↔ Xray-core」，不导入 `panel/`；
- `panel/` 是唯一的组装点，负责配置校验、core 组装与生命周期；
- `internal/` 不倒着依赖上面任何层。

## 运行时生命周期

```
cmd.run
  ├─ resolveConfigPath          路径解析（filepath，Windows 友好）
  ├─ parseConfigFile            读文件 -> 新 Config -> ApplyDefaults -> Validate
  ├─ logging.Setup              级别/格式/调用点
  ├─ showVersion                启动横幅（含 Xray-core 版本）
  ├─ panel.New(cfg).Start
  │    ├─ Config.Validate       纯本地校验，不触碰运行中的实例
  │    ├─ loadCore              构建 core.Config（DNS/路由/自定义 in-out/策略）
  │    ├─ server.Start          监听端口
  │    └─ 每节点: newAPIClient -> controller.New -> controller.Start
  │          ├─ GetNodeInfo     失败=可重试 -> 进入重试队列（进程继续跑）
  │          │                  返回 port=0 = 致命
  │          ├─ buildNodePlan   纯构建，无副作用
  │          ├─ applyPlan       先移除旧 plan，再添加新 plan，失败回滚
  │          └─ 用户/限流/规则/周期任务
  └─ watchConfig -> reloadConfig -> panel.Apply
```

### 不变量

1. **先校验后生效**：`Config.Validate()` 与 `buildNodePlan()` 都在触碰运行态之前执行，
   任何构建期错误（错误的 REALITY key、缺失证书、畸形面板 JSON）都不会造成停机。
2. **要么完整替换，要么不动**：`applyPlan` 先构建完整 plan，再移除旧 handler、添加新 handler；
   添加失败时把已经加进去的部分撤掉，并重新添加旧 plan（回滚）。回滚也失败才升级为致命错误。
3. **读取者看到完整状态**：`nodeInfo`、`userList`、`tag`、`plan` 只在同一把写锁内整体替换，
   读取方通过 `snapshot()` 拿到副本，不会读到「新 tag + 旧 plan」这种半更新组合。
4. **关闭幂等**：`Panel.Close()`、`Controller.Close()` 可在任意阶段重复调用；
   `startLocked` 中途失败会调用 `closeLocked` 回收已获得的资源。
5. **可重试不等于可放弃**：面板不可达时节点进入退避重试队列；配置类错误（不支持的节点类型、
   缺证书）立即致命并在日志中说明修复方式。

### 并发模型

| 位置 | 保护方式 | 说明 |
| --- | --- | --- |
| `Panel` 生命周期 | `access sync.Mutex` | Start/Close/Apply 序列化；重试 worker 通过 `stopCh` 停止 |
| `Controller` 生命周期 | `lifeMu sync.Mutex` | Start/Close 序列化 |
| `Controller` apply | `applyMu sync.Mutex` | 两个监控协程不会交错执行 remove/add |
| `Controller` 状态 | `stateMu sync.RWMutex` | nodeInfo/userList/tag/plan 整体发布与快照读取 |
| 限速器/规则表 | 各自内部锁 | 由 `common/limiter`、`common/rule` 负责 |

`node monitor` 与 `user monitor` 是两条独立协程（Xray-core `task.Periodic`），
它们共享限速状态时必须假定对方并发执行：所有跨协程可读数据都走快照。

## 错误分类

`internal/errs` 把错误分为两类：

- **致命（fatal）**：同样的输入再试也不会成功。例如节点类型不支持、`CertConfig` 缺失、
  core 配置构建失败、端口已被占用。启动期返回给 `cmd.run`，进程退出并打印原因。
- **可重试（retryable）**：面板暂时不可达、DNS 失败、连接被重置、超时。
  节点进入重试队列（初始 5s，指数退避，上限 300s，可配置），已生效的节点继续服务。

判断顺序：显式标记（`errs.Fatal/Retryable`）→ 已知瞬时条件（`net.Error`、`context` 超时、
`io.EOF`、DNS 错误、常见连接错误文案）→ 其余按致命处理。

## 日志约定

- 结构化字段：`component`（panel/controller/main）、`panel_type`、`panel_host`、`node_id`、
  `node_index`、`tag`、`uid`、`attempt`。用这些字段可以在上千行日志里按节点/用户定位。
- 级别语义：`error` 表示需要人工介入；`warn` 表示已自动处理（重试、回滚、跳过一个坏用户）；
  `info` 表示状态迁移（启动、apply、上报成功）；`debug` 表示每轮细节（流量计数、限速状态）。
- 敏感信息：API Key、UUID、用户密码、证书私钥一律不打印；`internal/logging.RedactSecret`
  提供统一脱敏（保留首尾指纹以便关联同一 secret）。
- 输出格式：`text`（默认，带时间戳）或 `json`（`Log.Format: json`，便于采集）。

## 与上游的关系

- `app/mydispatcher` 是 XrayR 对 Xray-core dispatcher 的替换实现，属于本项目的**继承代码**；
  它的存在意义是让限速/设备限制/规则检测/用户态统计插在真正的转发路径上。
- `api/` 的七个适配器是**继承并加固**的代码：面板协议路径保持不变，只修错误处理、
  超时、去冗余与日志。
- 新增的 `internal/`、`service/controller/runtime.go`、`panel/panels.go`、`panel/status.go`
  属于**新增**代码。
- `cmd/distro/all/all.go` 决定二进制里链接了哪些协议/传输。它必须与所绑定的 Xray-core 版本
  匹配：Xray-core v25.11 移除了 `headers/{srtp,utp,wechat,tls,wireguard}`，v26.11 起
  `httpupgrade` 必须显式注册。升级核心时这一文件是第一处要检查的地方。

## 状态端点（可选）

`Observability.Listen` 非空时，`panel.startStatusServerLocked` 启动 `internal/observability`：

| 端点 | 语义 |
| --- | --- |
| `/healthz` | 进程存活即 200 |
| `/readyz` | 至少一个节点处于 `running` 才 200，否则 503（用于探针，避免把流量导到没有节点的进程） |
| `/metrics` | Prometheus 文本：`xrayx_build_info{version,xray_core}`、`xrayx_uptime_seconds`、`xrayx_nodes{state}` |
| `/status` | JSON：XrayX 版本、所链接 Xray-core 版本、启动时间、运行标志、每节点 `panel_type/panel_host/node_id/tag/state/attempts/last_error` |

`/status` 里的 `last_error` 会经过 `sanitizeStatusError`：`key=`/`token=`/`muKey=` 等查询参数一律替换为 `***`，并截断到 300 字符，避免状态端点成为凭据外泄渠道。\n\n读取走 `panel/status.go` 的独立 `RWMutex`，因此 HTTP 协程不会与 `Close`/`Apply` 的生命周期锁
互相阻塞（否则 `Close` 等待 `Shutdown`、`Shutdown` 等待 handler 会死锁）。状态端点是**辅助**
能力：绑定失败只记 error，不阻止节点继续服务。
