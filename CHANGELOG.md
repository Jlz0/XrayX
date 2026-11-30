# Changelog

All notable changes to XrayX are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Every release records three facts:

- the XrayX version,
- the XrayR baseline commit this project was forked from,
- the Xray-core module version that is linked into the binary.

XrayX does **not** track the abandoned XrayR upstream. Xray-core is tracked on
purpose: see `docs/XRAY_CORE_TRACKING.md`.

## [Unreleased]

## [v1.0.0] - 2026-11-30

First independent release. Fork point and licence inheritance are recorded in
`docs/provenance/BASELINE.md`: this release is based on XrayR commit
`dd786ef3a956ef6f9182771180d9dd126ef9fc81` (tree `c1d35b09…`, 90 files, verified
by git blob SHA-1) and links Xray-core `v1.251015.0` (upstream release `v25.10.15`).

XrayRP `0.9.11` (`c9cb62a7…`) was consulted as a reference implementation only.

### Added

- `internal/version`: XrayX version/commit/build date injected via ldflags, plus
  the linked Xray-core version read from the Go build info. Printed at startup and
  by `XrayX version`, so a running node can always answer which core it drives.
- `internal/errs`: fatal vs retryable error classification, with transient-condition
  detection (timeouts, DNS, connection refused/reset, `context` cancellation).
- `internal/logging`: single place for log level/format setup, JSON output
  (`Log.Format: json`) and secret redaction helpers.
- `panel.Panel.Apply` hot reload: validate → stop → rebuild → rollback on failure;
  unchanged configurations are skipped.
- Panel retry queue: a node whose panel is unreachable is retried with exponential
  backoff (`Retry.InitialInterval` / `Retry.MaxInterval`, optional, defaults 5s/300s)
  while the process keeps serving the nodes that are already applied.
- `service/controller/runtime.go`: `nodePlan` build/apply/rollback, so a node is
  only replaced by a fully constructed plan.
- `panel/panels.go`: panel adapter registry with case-insensitive aliases and a
  single normalisation error that lists every supported panel type.
- `api/httpclient.go` / `api/helpers.go`: shared HTTP client (timeouts, idempotent
  retry policy, redacting logger), response validation, URL assembly, speed-limit
  conversion, local rule loading and safe rule compilation.
- `common/limiter/key.go`: one implementation of the `tag|email|uid` user key
  shared by the limiter and the rule manager.
- CI: `ci.yml` (gofmt, `go mod tidy` check, build, vet, `go test -race`, old-brand
  check), `xray-core-watch.yml` (weekly Xray-core release comparison that opens an
  issue with an upgrade checklist), rewritten `release.yml`/`docker.yml`/
  `codeql-analysis.yml`, grouped Dependabot config.
- Documentation set under `docs/`: architecture, optimisation list, cleanup list,
  bug-fix list, quality report, execution plan, compliance checklist, migration
  guide, panel guide, Xray-core tracking runbook, baseline provenance, decisions.
- Optional status endpoint (`Observability.Listen`): `/healthz`, `/readyz`,
  `/metrics` (Prometheus text) and a JSON `/status` document that reports the XrayX
  version, the linked Xray-core version, uptime and every node's
  `running|pending|failed` state with retry counts and the last error.
- `scripts/install.sh`: POSIX-sh installer that resolves the platform asset,
  verifies the published SHA-256 and installs the binary.
- Release pipeline: optional cosign signing of the checksum file (only when
  `COSIGN_PRIVATE_KEY` is configured) and the installer is shipped inside the
  archive; Docker image can additionally be mirrored to Docker Hub via
  `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN` without a second build.
- Panel adapters now carry a support level: `PMpanel` and `GoV2Panel` are marked
  experimental and say so once at startup; they keep working unchanged.

### Changed

- Node apply is transactional: handlers are built first, the previous plan is
  removed, the new plan is added, and any failure rolls the previous plan back.
- Controller state (`nodeInfo`, `userList`, `tag`, `plan`) is published under a
  single writer lock and read through snapshots; applies are serialised, so the
  node and user monitors can no longer interleave a remove/add pair.
- Configuration is parsed into a fresh structure on every load and reload, so keys
  removed from `config.yml` no longer survive in memory.
- Configuration hot reload watches the directory (atomic save, ConfigMap symlink
  switch), debounces events, reloads on a single worker, and keeps the running
  configuration when the new one is rejected.
- `-c/--config` handling uses `filepath` (Windows paths previously resolved to `.`)
  and accepts files whose extension is not a format viper knows (e.g.
  `config.yml.example`).
- Log messages carry structured fields (`component`, `panel_type`, `panel_host`,
  `node_id`, `node_index`, `tag`, `uid`, `attempt`) and no longer print per-round
  noise (`Limited users:`, per-user traffic lines moved to debug).
- `service.Service` is now just `Start()/Close()`; the redundant embedded
  `Restart` interface is gone.
- Docker image builds with the version injected, runs as a non-root user, and
  ships the sample configuration and assets.

### Fixed

See `docs/BUGFIXES.md` for the full list with root cause and verification. Highlights:

- TLS node without `ControllerConfig.CertConfig` panicked on start (nil deref).
- Unsupported `PanelType`/`NodeType` and `port: 0` killed the process via `panic`;
  they are now classified errors with actionable messages.
- A panel that was briefly unreachable panicked the whole process instead of being
  retried.
- Node changes could leave a node with no listener at all when the new
  configuration failed to build.
- Data races on controller state, and a lost-update race in the device limiter that
  allowed exceeding a configured device limit under concurrency.
- `process > burst` writes bypassed the rate limiter entirely.
- Dispatcher panicked when a connection had no inbound session, no source IP, or no
  routing context; `Dispatch` panicked on an invalid destination.
- Panel adapters panicked on truncated payloads, `data: null`, HTML error pages and
  missing rule files; HTTP 400 was treated as success; local rule files could
  produce a match-everything rule from a blank line.
- Panel API keys, user UUIDs/passwords and full response bodies leaked into logs and
  error messages; verified output is now `?key=***&muKey=***`.
- `newV2board` never decoded `tls_settings.xver` (unexported field), so REALITY
  nodes always ran with `proxy_protocol_ver: 0`.
- `gov2panel`/`bunpanel` ignored the configured `SpeedLimit`.
- Traffic counters grew without bound when `DisableUploadTraffic` was enabled.
- Certificate renewal, CSR/PEM handling and `certificates[0]` indexing could panic.
- `serverstatus` reported `%!s(<nil>)` on success, failed entirely on Windows/`/proc`-less
  containers, and tripped `go vet` on a dynamic format string.
- Legacy network-only tests hung or failed offline; they are now gated behind
  `XRAYX_PANEL_INTEGRATION=1`; 109 offline unit tests (161 `Test` functions total)
  now cover the paths that previously had no automated check.

### Removed

- `README_Fa.md`, `README-vi.md`: stale translations of a deleted upstream project.
- `.github/workflows/stale.yml`: stale-bot that would auto-close security follow-up
  issues.
- Dead code: `service.Restart`, commented-out `logPrefix`/DNS-init blocks,
  `statsOutboundWrapper` unused fields, `mylego.getCertConfig`, `rate.Writer.w`,
  an unreachable branch in `bunpanel`, duplicated `EnableTrace()` and duplicated
  `CanSpliceCopy` assignment.
- Duplicated adapter internals superseded by `api/httpclient.go` and
  `api/helpers.go` (about 660 lines).
- `android/arm64` release target: `github.com/wlynxg/anet` (via xray-core ->
  `pion/stun`) uses `//go:linkname zoneCache net.zoneCache` in an android-only
  file, which the Go 1.23+ linkname checker rejects, so the target produced no
  binary. Termux users run the `linux-arm64-v8a` build; a local `GOOS=android`
  build is still possible with `-ldflags=-checklinkname=0` (documented in
  `docs/EXECUTION_PLAN.md`).

### Security

- Bound Xray-core: `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0`
  (upstream release `v26.11.9`, tag commit `676eaf66f8f05d4d558ee7a74b4736623d3feeb9`),
  up from `v1.251015.0` (upstream `v25.10.15`).
  This follows upstream security work that only reaches XrayX through a version bump,
  including the default TCP-listener MPTCP mitigation shipped in `v26.10.31` as a
  response to the Linux kernel IPv4 MPTCP vulnerability (XrayRP 0.9.11 tracks the same
  item). The upgrade also picks up the upstream removal of the plaintext Shadowsocks
  cipher, which XrayX now rejects explicitly instead of silently accepting.
  Verified with `go build`, `go vet`, `gofmt`, `go test ./...` and a startup smoke run
  that reports `Xray 26.11.9 started`; the procedure is documented in
  `docs/XRAY_CORE_TRACKING.md`.
- Panel credentials, user secrets and response bodies are redacted from logs and
  errors.
- Release assets are checksummed (md5/sha1/sha256/sha512 + `.sha256`), and the
  `geoip.dat`/`geosite.dat` downloads fail the release on checksum mismatch.
- Old brand and module path are enforced out of source and build files by CI.

### Upgrade notes

- Existing XrayR `config.yml` files run unchanged. Two new optional keys exist:
  `Log.Format` and `Retry.{InitialInterval,MaxInterval}`.
- Behaviour changes to be aware of: POST reports are no longer retried blindly;
  `SpeedLimit` now takes effect on gov2panel/bunpanel nodes; configuration is
  validated at startup and reload time, so an invalid configuration fails early
  instead of half-starting. See `docs/OPTIMIZATION.md`.
- Xray-core `v26.11.9` upgrade notes:
  - plaintext Shadowsocks users (`none`/`plain`) are refused with an explicit error —
    move those nodes to an AEAD cipher;
  - `ControllerConfig.DisableIVCheck` is accepted but no longer has any effect
    (upstream removed the knob; replay protection is mandatory);
  - Go `1.27` is required by the new module graph.

[v1.0.0]: https://github.com/Jlz0/XrayX/releases/tag/v1.0.0
