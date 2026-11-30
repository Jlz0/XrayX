# XrayX

XrayX is a **panel backend framework**: it talks to panels such as sspanel-uim and
v2board, pulls node and user configuration, and drives Xray-core.

It is an independent derivative of the (now abandoned) official
[XrayR](https://github.com/XrayR-project/XrayR). It is **not** an XrayR upstream
tracker, and it is **not** a proxy core.

- Version: `v1.0.0`
- Baseline: XrayR `dd786ef3a956ef6f9182771180d9dd126ef9fc81` (2025-12-08) — see
  [docs/provenance/BASELINE.md](docs/provenance/BASELINE.md)
- Proxy core: Xray-core `v1.260327.1-0.20261109052709-676eaf66f8f0` (upstream release
  `v26.11.9`) — upgrade runbook in [docs/XRAY_CORE_TRACKING.md](docs/XRAY_CORE_TRACKING.md)
- License: MPL-2.0 (inherited from XrayR and Xray-core, see [LICENSE](LICENSE))
- Repository: https://github.com/Jlz0/XrayX

## Scope: framework layer, not core layer

| Layer | In scope for XrayX | What v1.0.0 does |
| --- | --- | --- |
| Panel backend framework (API adapters, config sync, runtime lifecycle, hot reload, multi-panel/multi-node, traffic reporting, speed/device limits, detection rules) | **yes** | all v1.0.0 work happens here |
| Proxy core (protocols, transports, cryptography, upstream security fixes) | **no** (provided by Xray-core) | only version tracking: pin, subscribe, upgrade on schedule |

The split matters because the two layers fail differently: framework defects look
like "config does not apply", "traffic is lost", "process dies", "node silently
dead"; core defects look like "protocol is unsafe" or "throughput regressed". The
work, risk and review process are not comparable.

## What v1.0.0 changes

See [docs/BUGFIXES.md](docs/BUGFIXES.md), [docs/QUALITY.md](docs/QUALITY.md) and
[docs/OPTIMIZATION.md](docs/OPTIMIZATION.md). Summary:

- **Runtime lifecycle rebuilt**: configuration is validated before it is applied; a
  node change is fully built, then swapped, and rolled back on failure; a failed hot
  reload keeps the previous configuration running.
- **An unreachable panel no longer kills the process**: errors are classified as
  fatal or retryable, and retryable nodes go into an exponential-backoff retry queue.
- **Concurrency**: node state, user list, limiter and rule tables are lock-protected
  and read through snapshots; data races and map-write panics are gone.
- **Crash fixes**: nil dereferences on TLS nodes without `CertConfig`, in the
  dispatcher without an inbound session, and in the limiter without a source IP.
- **Observability**: structured log fields (panel/node/tag/uid), a startup banner
  that includes the linked Xray-core version, and no secrets in logs.
- **Configuration compatibility**: an existing XrayR `config.yml` runs unchanged; the
  only additions are optional blocks (`Log.Format`, `Retry`, `Observability`).
- **Optional status endpoint**: `Observability.Listen` exposes `/healthz`, `/readyz`,
  `/metrics` and `/status` (XrayX version, linked Xray-core version, per-node
  `running/pending/failed` state with retry counts).

## Quick start

One-shot install (downloads the release asset, verifies SHA-256, installs to
`/usr/local/bin/XrayX`):

```bash
curl -fsSL https://raw.githubusercontent.com/Jlz0/XrayX/main/scripts/install.sh | sh
VERSION=v1.0.0 INSTALL_DIR=$HOME/.local/bin sh scripts/install.sh   # explicit version/dir
```

Manual:

```bash
cp release/config/config.yml.example config.yml
$EDITOR config.yml            # at minimum ApiHost / ApiKey / NodeID
./XrayX --config ./config.yml
./XrayX version              # also prints the linked Xray-core version
```

### Build from source

```bash
go build -trimpath -ldflags "-s -w \
  -X github.com/Jlz0/XrayX/internal/version.Version=v1.0.0 \
  -X github.com/Jlz0/XrayX/internal/version.Commit=$(git rev-parse --short HEAD) \
  -X github.com/Jlz0/XrayX/internal/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o XrayX .
```

`go.mod` is the source of truth for the Go version. CI checks `gofmt`, `go vet`,
`go test -race`, `go mod tidy`, and that no old brand or module path is left behind.

### Docker

```bash
docker run -d --name xrayx --network host \
  -v $PWD:/etc/XrayX \
  ghcr.io/jlz0/xrayx:1.0.0
```

## Configuration compatibility

- An XrayR v0.9.x `config.yml` works as-is.
- New keys are optional: `Log.Format` (`text` default, or `json`) and
  `Retry.InitialInterval` / `Retry.MaxInterval` (seconds, defaults 5 / 300).
- No incompatible change in v1.0.0. Future incompatible changes are documented under
  "Upgrade notes" in `CHANGELOG.md` with migration steps.

## Versioning

- XrayX has its own semantic version line starting at `v1.0.0`; the XrayR `0.9.x`
  numbering is not continued.
- `v1.x` keeps configuration and CLI compatibility; breaking changes require `v2.0.0`.
- Every release records the XrayX version, the XrayR baseline commit and the
  Xray-core version.

## Xray-core security follow-up

XrayX does not track the abandoned XrayR upstream, but it must track Xray-core:

1. the pinned version lives in `go.mod` and is visible at startup and in `XrayX version`;
2. Dependabot opens PRs for `github.com/xtls/xray-core`, and a weekly
   `Xray-core follow-up` workflow compares the pin with the latest upstream release
   and opens an issue;
3. the upgrade procedure and changelog rules are in
   [docs/XRAY_CORE_TRACKING.md](docs/XRAY_CORE_TRACKING.md).

## License and attribution

Based on XrayR (commit `dd786ef3a956ef6f9182771180d9dd126ef9fc81`) and Xray-core
(`v26.11.9`, module version `v1.260327.1-0.20261109052709-676eaf66f8f0`). Both are published under **MPL-2.0**; XrayX is released under the
same license, and renaming does not change the license inheritance. Original
copyright notices and `LICENSE` are preserved; modified files remain MPL-2.0. Upstream
names appear only in factual attribution (this file, `CHANGELOG.md`,
`docs/provenance/`), never as an endorsement claim.
