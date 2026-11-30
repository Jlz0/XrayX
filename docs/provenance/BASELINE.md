# Baseline provenance

This file records exactly which upstream state XrayX v1.0.0 was forked from, and
how that was verified. Keep it updated whenever the baseline is re-examined.

## XrayR baseline

| Item | Value |
| --- | --- |
| Upstream repository | https://github.com/XrayR-project/XrayR |
| Baseline commit | `dd786ef3a956ef6f9182771180d9dd126ef9fc81` |
| Baseline commit subject | `fix: disable splice copy to fix usage report (#757)` |
| Baseline commit date | 2025-12-08 |
| Root tree SHA-1 | `c1d35b09b43eb4671ae4cd35c5abf05d04447468` |
| Files in baseline tree | 90 |
| Latest upstream *release tag* | `v0.9.4` (2024-07-21) |
| Version string in baseline source | `0.9.6` (`cmd/version.go`) — bumped on master but never tagged |
| Upstream status | repository content deleted on 2026-05-11…2026-07-02; HEAD `5ceba41540a479fb8f5d9196a8ca3c22ab9e390e` ("Clear all files") has an empty tree |

The upstream default branch no longer contains any source file, so the commit
above — not `master` — is the traceable baseline.

### How it was verified

The local baseline copy has no `.git` directory, therefore the commit identity was
established by comparing content, not by reading git metadata:

1. the upstream tree was fetched through the GitHub API
   (`/repos/XrayR-project/XrayR/git/trees/c1d35b09b43eb4671ae4cd35c5abf05d04447468?recursive=1`);
2. for every path, the local file was hashed the same way git hashes a blob
   (`SHA-1("blob <size>\0" + content)`) and compared with the `sha` in the tree;
3. the file count also matches (90 blobs on both sides).

Spot-checked files (all identical):

| Path | git blob SHA-1 |
| --- | --- |
| `go.mod` | `2f9fc4f2fd166ddd47fb372e94f177baa8d232f0` |
| `service/controller/controller.go` | `825c7e2dfcbbcb9f70b1104e9ffb17424ec04196` |
| `service/controller/userbuilder.go` | `8d517b0af6769b134c1457046d5b0c6f563e3fb9` |
| `panel/panel.go` | `be7f906d864dea888f0cf4376e35b38c67f8d5b4` |
| `app/mydispatcher/default.go` | `be5a625514c4548cd36a74070a7f945eb0e1a240` |
| `cmd/root.go` | `3fb87c4be7b068ebb525b7d053f320d48483c896` |
| `api/sspanel/sspanel.go` | `49ff9e6562b6e3b1a90b6bfd8b028b55861c8820` |
| `common/limiter/limiter.go` | `f919adbb57ae88e669ec642ff4e23ebb8b49fa3b` |
| `.gitignore` | `0aada641f87279a6a1fc975ca6e2d16b9ae2efa6` |

`baseline-manifest.txt` in this directory lists the SHA-256 of every baseline
file together with the aggregate content fingerprint
`dadc67d5c66f06fea6e05fdc0e9f6cc260e65b48b7944adda0e5db7bc872afa9`
(SHA-256 over the sorted manifest lines). Anyone with the upstream repository can
re-derive both values and prove the fork point.

## Xray-core binding

| Item | Value |
| --- | --- |
| Module | `github.com/xtls/xray-core` |
| Module version pinned in `go.mod` | `v1.260327.1-0.20261109052709-676eaf66f8f0` |
| Corresponding upstream release | `v26.11.9` (2026-11-09, tag commit `676eaf66f8f05d4d558ee7a74b4736623d3feeb9`) |
| Release at fork time (first pass) | `v1.251015.0` / upstream `v25.10.15`; upgraded before the v1.0.0 release once network was available |
| Upgrade status | **done** — see `CHANGELOG.md` → `### Security` and `docs/XRAY_CORE_TRACKING.md` |

The Xray-core version is also printed at startup and by `XrayX version`
(`internal/version.XrayCoreVersion()` reads it from the Go build info), so a
running node always answers "which core am I driving" without inspecting `go.mod`.

## XrayRP reference

| Item | Value |
| --- | --- |
| Repository | https://github.com/Mtoly/XrayRP |
| Reference version | `0.9.11` |
| Reference commit | `c9cb62a7aaff3e07843bf0b94aa6dbc63100d76f` |
| Relationship | **reference implementation only** — XrayX does not track its releases and merges nothing automatically |

Designs consulted in XrayRP 0.9.11: runtime boundary separation between panel
adapters and the core runtime, apply invariants (a configuration becomes live only
after it is fully built), and the changelog discipline of recording every
Xray-core bump under "Security".
