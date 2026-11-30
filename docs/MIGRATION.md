# 从 XrayR 迁移到 XrayX

## 兼容性结论

XrayR v0.9.x 的 `config.yml` 在 XrayX v1.0.0 上**不需要修改**即可运行。
以下迁移步骤主要处理“命名、路径、启动方式”的变化，而不是配置格式的变化。

## 1. 二进制与路径

| 项目 | XrayR | XrayX |
| --- | --- | --- |
| 二进制 | `XrayR` | `XrayX` |
| 配置目录（示例） | `/etc/XrayR` | `/etc/XrayX` |
| Docker 镜像 | 上游自行构建 | `ghcr.io/jlz0/xrayx` |
| 容器内配置路径 | `/etc/XrayR/config.yml` | `/etc/XrayX/config.yml` |

`--config/-c` 的语义不变；目录改名只是为了让品牌彻底一致。若沿用旧的 `/etc/XrayR` 目录，
XrayX 也能正常读取——把 `-c` 指过去即可（配置里的相对路径按配置文件所在目录解析）。

## 2. 配置迁移

1. 直接复用旧 `config.yml`。启动后会做本地校验，常见报错与处理：

   | 报错 | 原因 | 处理 |
   | --- | --- | --- |
   | `unsupported PanelType "xxx"` | 面板类型拼写错误 | 用 `SSpanel`/`NewV2board`/`PMpanel`/`Proxypanel`/`V2RaySocks`/`GoV2Panel`/`BunPanel`（大小写与常见别名均可） |
   | `ApiConfig.ApiHost is required` | 缺少面板地址 | 补齐地址 |
   | `ApiConfig.NodeID must be > 0` | 节点 ID 未填 | 面板里查真实节点 ID |
   | `configure the same node (...)` | 同一面板同一节点被配置了两次 | 删除重复的 `Nodes` 条目 |
   | `node ... has TLS enabled but ControllerConfig.CertConfig is missing` | 节点启用 TLS 但没有证书配置 | 补 `CertConfig`（`CertMode: none` 可显式关闭 TLS） |

2. 可选新字段（不填则行为与 XrayR 相同）：

   ```yaml
   Log:
     Format: json        # 可选：text（默认）/ json
   Retry:                # 可选：面板不可达时的退避
     InitialInterval: 5  # 秒
     MaxInterval: 300    # 秒
   ```

3. 把 `PrivateKey` 注释里的 `./XrayR x25519` 改成 `./XrayX x25519`（仅注释，不影响运行）。

## 3. 行为差异（有意为之）

| 场景 | XrayR 行为 | XrayX 行为 |
| --- | --- | --- |
| 启动时面板不可达 | 进程 panic 退出 | 节点进入重试队列，进程继续运行，日志 `warn` |
| 节点配置变更、新配置无效 | 先删旧节点，再报错，节点处于无监听状态 | 先构建新配置；失败则保留旧节点继续服务 |
| 热重载失败 | 进程 panic | 保留旧配置继续运行，日志 `error` |
| 配置校验失败 | 部分场景 panic | 启动期致命错误并打印具体原因与修复提示 |
| 日志 | 无结构化字段 | 带 `panel_type/panel_host/node_id/tag/uid` 字段 |
| `DisableUploadTraffic: true` | 计数器仍然累加不归零（会无界增长） | 明确归零并 debug 记录“按配置不上报” |

## 4. 升级检查清单

```bash
# 1. 构建 & 静态检查
gofmt -l . && go build ./... && go vet ./... && go test ./... -race

# 2. 用旧配置直接启动
./XrayX --config /etc/XrayR/config.yml

# 3. 确认版本与核心
./XrayX version

# 4. 观察一个上报周期（默认 60s）
#    - 日志出现 "node started" / "reported N user(s)"
#    - 面板侧流量与在线数正常

# 5. 热重载演练：改一个无关字段（例如 Log.Level），确认日志出现
#    "configuration file changed" -> "configuration applied"
```

## 5. 回滚

XrayR 与 XrayX 的配置文件互相兼容，回滚只需要把二进制换回 `XrayR` 并指向同一份配置。
两个项目不会写同一个状态文件（证书目录由 `CertConfig` 决定，未变），因此不需要清理。
