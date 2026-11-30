# 代码清理清单（v1.0.0）

原则：删除前确认无引用（import、构建标签、脚本、配置引用）；不确定的进「待确认清单」，
不直接删。面板/配置兼容所需的代码**一律不删**。

引用检查方法：

```bash
grep -rn "<symbol>" --include='*.go' .          # 代码引用
grep -rn "<file>" .github/ Dockerfile *.md docs/ # 构建与文档引用
go build ./... && go vet ./...                   # 构建期验证
```

---

## 一、删除的文件

| 文件 | 理由 | 引用检查结果 | 验证 |
| --- | --- | --- | --- |
| `README_Fa.md` | 上游波斯语 README 的逐字翻译，描述的是已废弃的 XrayR、安装脚本指向 `XrayR-release` 仓库、徽章指向已清空的上游；对 XrayX 全是失效信息 | `grep -rn "README_Fa" .` 仅上游 README 的互链，已在新 README 中移除 | 无构建引用；`go build ./...` 通过 |
| `README-vi.md` | 同上（越南语） | `grep -rn "README-vi" .` 同上 | 同上 |
| `.github/workflows/stale.yml` | 陈旧 issue 自动关闭 bot（`actions/stale@v5`，节点运行时已废弃）。仓库尚未建，且项目策略是「安全跟进 issue 不应被自动关闭」 | `grep -rn "stale" .github/` 无引用 | workflow 列表只剩 ci/release/docker/codeql/xray-core-watch |

> `README.md` 与 `README-en.md` 未删除，而是**重写**为 XrayX 的说明（保留对上游的事实性署名）。

## 二、删除的代码（死代码 / 冗余实现）

| 位置 | 内容 | 理由 | 引用检查结果 |
| --- | --- | --- | --- |
| `service/service.go` | 内嵌的 `Restart` 接口 | 只是重复声明 `Start/Close`，没有任何额外语义；实现方（`controller.Controller`）已经有这两个方法 | `grep -rn "service.Restart"` 无结果；`Service` 接口仍被 `panel.Panel` 使用 |
| `service/controller/controller.go` | 注释掉的 `logPrefix()` | 死代码，日志已改用结构化字段 | 无引用 |
| `service/controller/controller.go` | 注释掉的「init controller's DNS config」循环 | 死代码；DNS 配置由 core 统一构建 | 无引用 |
| `service/controller/control.go` | `statsOutboundWrapper.pm`、`.sm` 字段 | 声明后从未使用（只在结构体字面量里赋值） | `grep -rn "\.pm\b\|\.sm\b"` 无其它使用 |
| `service/controller/control.go` | `if _, _ = stats.GetOrRegisterCounter(...); true { // no-op }` | 无意义写法；改为 `registerUserCounters` 并检查错误 | 无外部引用 |
| `service/controller/control.go` | `removeInbound`/`removeOutbound` 单标签包装 | 被 `runtime.go` 的批量版本取代 | 无引用 |
| `service/controller/inboundbuilder.go` | `proxySetting, _ := proxySetting.(*conf.ShadowsocksServerConfig)` | 变量遮蔽的死代码（断言结果必然成功，且后续只操作遮蔽后的变量） | 无引用 |
| `app/mydispatcher/default.go` | `mylego.getCertConfig()` | 零引用函数 | `grep -rn "getCertConfig"` 无结果 |
| `app/mydispatcher/default.go` | 重复的 `sessionInbound.CanSpliceCopy = 3` 赋值 | 复制粘贴 | — |
| `app/mydispatcher/default.go` | `Dispatch`/`DispatchLink` 中整段重复的 sniffing 逻辑 | 抽取为 `dispatchWithSniffing` | 行为由 `default_test.go` 覆盖 |
| `common/limiter/rate.go` | `Writer.w io.Writer` 字段 | 赋值后从未读取 | 无引用 |
| `api/bunpanel/bunpanel.go` | 不可达的第二个 `if err != nil` 分支 | 复制残留 | 无引用 |
| `api/proxypanel/proxypanel.go` | 重复的 `EnableTrace()` 调用 | 一次即够 | — |
| `api/*`（7 个适配器） | 7 份 `readLocalRuleList`、6 份 resty 初始化、6 份 `parseResponse` 校验、6 份 `assembleURL`、27 处重复的 `SpeedLimit` 换算、6 处 `regexp.MustCompile` 规则转换、5 份 pmpanel 类型映射、7 份 proxypanel URL 拼接、3 份 `inbounds[0]` 断言、3 份 sspanel `split` 下标 | 重复实现，收敛到 `api/httpclient.go`、`api/helpers.go` 与各包内的单一辅助函数 | 每个被删副本都有对应单测锚定行为（见 `docs/QUALITY.md`） |
| `.github/build/friendly-filenames.json` | 保留 | 仍被 release workflow 用于产物命名 | — |

## 三、重命名带来的清理

| 项 | 处理 |
| --- | --- |
| `go.mod` module | `github.com/XrayR-project/XrayR` → `github.com/Jlz0/XrayX`（45 个文件、169 处字符串同步替换） |
| 品牌字符串 | `cmd/root.go`（`Use`）、`cmd/version.go`（`codename`/`Short`）、`Dockerfile`、`config.yml.example`、CI、错误文案、`config.proto` 的 `package`/`go_package`/`csharp_namespace`/`java_package` 及生成的 `config.pb.go` 描述符（`xrayr.app.mydispatcher` → `xrayx.app.mydispatcher`，字节长度不变，描述符保持自洽）、`api/v2raysocks` 的 User-Agent |
| 版本号 | `0.9.6` → `v1.0.0`，并改为 ldflags 注入 + 运行时读取 Xray-core 版本（`internal/version`） |
| 文档 URL | `xrayr-project.github.io/XrayR-doc/...` → `github.com/Jlz0/XrayX/blob/main/docs/PANELS.md`（错误信息里的帮助链接不再指向废弃文档） |
| 目录示例 | `/etc/XrayR` → `/etc/XrayX`（配置示例注释、Dockerfile） |
| README 徽章 | 上游 stars/forks/telegram 徽章全部移除（仓库尚不存在，且不应继承上游社群身份） |

## 四、待确认清单（未删除，需要所有者决策）

| 项 | 现状 | 为什么没删 | 建议 |
| --- | --- | --- | --- |
| `release/config/geoip.dat`、`geosite.dat` | 基线自带的 9.4MB + 4.7MB 二进制资产 | 运行/发布都需要；但仓库内保留大二进制不利版本管理 | 决策点：是否改为 release 时下载（workflow 已实现校验下载），仓库内只留 `.gitkeep` |
| `api/pmpanel`、`api/gov2panel` | 无实际使用方时属于维护负担 | 可能是你的生产面板之一，删了会破坏兼容 | 见 `docs/DECISIONS.md` D4 |
| `api/*` 里 `compareVersion` 对非纯数字版本串的处理 | 面板版本判定逻辑（`v2023.1` 会被当成数字位算） | 改动会影响「老面板走 legacy API」的判定 | 等你确认在用的面板版本后统一 |
| `newV2board.parseV2rayNodeResponse` 无条件构造 REALITY 配置 | 非 REALITY 节点也带一份近乎空配置 | 可能被面板侧依赖（字段存在与否） | 需要真实节点回归后再改 |
| `proxypanel` 每请求 `EnableTrace()` | 有开销、无消费方 | 改变可观察行为（trace 字段） | 低优先级 |
| `gov2panel` 自建 `gclient` + `Retry(3)`，与 resty 适配器语义不一致（POST 会重试） | 可能重复上报流量 | 需要改该面板协议层 | 建议下一版统一到 `api.NewHTTPClient` |
| `common/mylego` 的 `recover` | lego 对畸形 CA 响应仍可能 panic | 作为最后防线保留 | 保留 |
| `go-cache` 惰性过期策略 | `cleanupInterval=0` 后过期项靠读取时清理 | 内存上界为「inbound × 用户数」 | 用户量大时再考虑换 store |

## 五、清理后的规模

| 指标 | 基线 | v1.0.0 |
| --- | --- | --- |
| 文件数（不含新增文档/CI） | 90 | 95 个 Go 文件（+ `internal/` 4 包、`panel/panels.go`、`panel/status.go`、`service/controller/runtime.go`、`api/httpclient.go`、`api/helpers.go`、`common/limiter/key.go`、`scripts/install.sh`；− 3 个被删文件） |
| Go 代码行数 | 8822 | 13223（含测试 3364；去重约 −660 行，新增基础设施、可观测与注释约 +4400 行） |
| 测试文件 | 12 | 31（新增 19 个，161 个 `Test` 函数） |
| `gofmt` 不干净文件 | 4 | 0 |
| `go vet` 告警 | 3 类 | 0 |
