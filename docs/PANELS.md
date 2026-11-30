# 面板对接（PANELS）

XrayX 通过 `api.API` 接口对接面板。七个适配器沿用 XrayR 的请求路径与参数，
XrayX 只在此之上做错误处理、超时、去冗余与日志加固。

## 支持的面板类型

| `PanelType`（任意大小写/常见别名） | 包 | 支持级别 | 说明 |
| --- | --- | --- | --- |
| `SSpanel` | `api/sspanel` | stable | sspanel-uim 系列；额外拉取 `rulelist` 检测规则 |
| `NewV2board` | `api/newV2board` | stable | v2board 及其衍生（Xboard 等），`v2board` 作为别名 |
| `Proxypanel` | `api/proxypanel` | stable | Proxypanel |
| `V2RaySocks` | `api/v2raysocks` | stable | V2RaySocks |
| `BunPanel` | `api/bunpanel` | stable | BunPanel |
| `PMpanel` | `api/pmpanel` | **experimental** | 保留兼容，不在回归套件覆盖范围；启动时打 warn |
| `GoV2Panel` | `api/gov2panel` | **experimental** | 同上（其协议层自带重试，与其它适配器语义不完全一致） |

支持级别只是维护承诺的标注，不影响可用性。`experimental` 的判定在
`panel/panels.go` 的注册表里，改一个布尔即可升降级。

新增面板的步骤：

1. 在 `api/<name>/` 实现 `api.API`；
2. 在 `panel/panels.go` 的 `panelAdapters` 里加一条（canonical name + 别名 + 构造函数）；
3. 在 `docs/PANELS.md` 与本表登记。

> 不再需要在 `panel.go` 的启动路径里改 switch —— 适配器注册表是唯一入口。

## 节点类型

`NodeType` 决定 inbound/outbound 的构建方式：

| NodeType | 说明 |
| --- | --- |
| `V2ray` | VMess/VLESS 通用节点，配合 `EnableVless`/`VlessFlow` 切到 VLESS |
| `Vmess` | 强制 VMess |
| `Vless` | 强制 VLESS |
| `Trojan` | Trojan，支持 fallback |
| `Shadowsocks` | SS（含 2022 系列） |
| `Shadowsocks-Plugin` | SS + 前置传输（ws/grpc/…），会自动多开一个 `port+1` 的 dokodemo-door |

传输层支持：`tcp`、`websocket`、`grpc`、`httpupgrade`、`splithttp/xhttp`；
安全层：`tls`、`reality`（本地配置或面板下发）。

## 面板 API 约定

- `GetNodeInfo()` / `GetUserList()` 在内容未变化时返回哨兵错误
  `api.NodeNotModified` / `api.UserNotModified` / `api.RuleNotModified`，XrayX 依赖该约定
  避免无意义的 apply；
- 返回 `port == 0` 视为致命配置错误（面板未就绪或节点未配置）；
- 面板暂时不可达（超时、连接失败、5xx）按**可重试**处理：节点进入退避重试队列，
  已生效节点不受影响。

## 常见问题

**面板返回的节点配置里含无法解析的 `custom_config`**
XrayR 时代会直接 panic。现在返回带上下文的致命错误，并提示对齐面板的 custom config 文档；
把该节点的 `DisableCustomConfig` 设为 `true` 可以跳过面板下发的自定义配置。

**Shadowsocks 用了 `none`/`plain` 加密**
Xray-core v25.11 起移除了明文 cipher（`CipherType_NONE`）。XrayX 现在会在用户构建阶段
报错并跳过该用户，日志形如 `plaintext shadowsocks cipher "none" was removed in Xray-core v25.11`。
把面板上的加密方式改成 AEAD（`aes-256-gcm`/`chacha20-ietf-poly1305`/2022 系列）即可。

**`DisableIVCheck` 不再生效**
上游移除了该开关，重放保护不再可配置。配置项仍被接受（保证旧配置能启动），但没有任何效果。

**Shadowsocks-Plugin 的 2022 密钥长度不足**
v2board 存放原始 16/32 字节 key，Xray-core 需要 base64。XrayX 在
`checkShadowsocksPassword` 里统一转换；长度不足的用户会被跳过并记一条 `error` 日志，
不会影响同节点其它用户。

**同一用户在多节点重复计数**
确认每个节点使用独立的 `ApiConfig.NodeID`；`Nodes` 里 `(PanelType, ApiHost, NodeID)`
重复会被配置校验直接拒绝。
