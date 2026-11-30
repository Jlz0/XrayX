#!/bin/sh
# XrayX installer.
#
# Downloads a release asset, verifies its SHA-256 and installs the binary.
# POSIX sh only: it must run on Alpine, Debian, FreeBSD and macOS without bash.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/Jlz0/XrayX/main/scripts/install.sh | sh
#   VERSION=v1.0.0 sh scripts/install.sh
#   INSTALL_DIR=$HOME/.local/bin sh scripts/install.sh
#   sh scripts/install.sh --print-asset     # resolve the asset name only
set -eu

REPO="Jlz0/XrayX"
BINARY="XrayX"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
VERSION="${VERSION:-latest}"
PRINT_ASSET_ONLY=0

# Helpers are defined before the argument loop because the loop can call usage().
die() {
	echo "error: $*" >&2
	exit 1
}

# usage prints the header block of this file. When the script is piped
# (`curl … | sh`) $0 is the shell name, not a file, so the embedded copy is used
# instead of failing with "sed: can't read sh".
usage() {
	if [ -f "$0" ] && [ -r "$0" ]; then
		sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'
		return
	fi
	cat <<'USAGE'
XrayX installer.

Downloads a release asset, verifies its SHA-256 and installs the binary.
POSIX sh only: it must run on Alpine, Debian, FreeBSD and macOS without bash.

Usage:
  curl -fsSL https://raw.githubusercontent.com/Jlz0/XrayX/main/scripts/install.sh | sh
  VERSION=v1.0.0 sh scripts/install.sh
  INSTALL_DIR=$HOME/.local/bin sh scripts/install.sh
  sh scripts/install.sh --print-asset     # resolve the asset name only
USAGE
}

for arg in "$@"; do
	case "$arg" in
	--print-asset) PRINT_ASSET_ONLY=1 ;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "unknown argument: $arg" >&2
		exit 2
		;;
	esac
done

# resolve_asset maps the running platform onto the release file naming scheme
# used by .github/build/friendly-filenames.json.
resolve_asset() {
	os=$(uname -s)
	arch=$(uname -m)

	case "$os" in
	Linux) os_key="linux" ;;
	Darwin) os_key="macos" ;;
	FreeBSD) os_key="freebsd" ;;
	OpenBSD) os_key="openbsd" ;;
	MINGW* | MSYS* | CYGWIN*)
		die "this installer targets Linux/macOS/BSD; on Windows download XrayX-windows-64.zip (or -32.zip) from the release page and extract it"
		;;
	*) die "unsupported operating system: $os (supported: Linux, Darwin, FreeBSD, OpenBSD)" ;;
	esac

	case "$arch" in
	x86_64 | amd64) arch_key="64" ;;
	i386 | i486 | i586 | i686) arch_key="32" ;;
	aarch64 | arm64) arch_key="arm64-v8a" ;;
	armv7l | armv7) arch_key="arm32-v7a" ;;
	armv6l | armv6) arch_key="arm32-v6" ;;
	# armv5 has its own asset (linux-arm32-v5); armv8l is a 32-bit userland on an
	# arm64 kernel, which runs the armv7 build.
	armv5tel | armv5l | armv5) arch_key="arm32-v5" ;;
	armv8l) arch_key="arm32-v7a" ;;
	ppc64le) arch_key="ppc64le" ;;
	riscv64) arch_key="riscv64" ;;
	s390x) arch_key="s390x" ;;
	mips64) arch_key="mips64" ;;
	mips64el) arch_key="mips64le" ;;
	mipsel) arch_key="mips32le" ;;
	mips) arch_key="mips32" ;;
	*) die "unsupported architecture: $arch (see the release page for the published assets)" ;;
	esac

	# macOS names its assets "macos-64"/"macos-arm64-v8a", everything else keeps
	# the "<os>-<arch>" pattern produced by the release workflow.
	if [ "$os_key" = "macos" ]; then
		echo "macos-${arch_key}"
		return
	fi
	echo "${os_key}-${arch_key}"
}

ASSET="$(resolve_asset)"
if [ "$PRINT_ASSET_ONLY" = "1" ]; then
	echo "${BINARY}-${ASSET}"
	exit 0
fi

if [ "$VERSION" = "latest" ]; then
	BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
	BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

ARCHIVE="${BINARY}-${ASSET}.zip"
URL="${BASE_URL}/${ARCHIVE}"
CHECKSUM_URL="${URL}.sha256"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v unzip >/dev/null 2>&1 || die "unzip is required"

echo "downloading ${URL}"
curl -fsSL --retry 3 --retry-delay 2 "$URL" -o "${TMP_DIR}/${ARCHIVE}" ||
	die "download failed: ${URL}"

# Verify the checksum whenever the release publishes one and a checksum tool
# exists; a mismatch is always fatal.
if curl -fsSL --retry 3 "$CHECKSUM_URL" -o "${TMP_DIR}/${ARCHIVE}.sha256" 2>/dev/null; then
	if command -v sha256sum >/dev/null 2>&1; then
		(cd "$TMP_DIR" && sha256sum -c "${ARCHIVE}.sha256") || die "checksum verification failed"
	elif command -v shasum >/dev/null 2>&1; then
		expected=$(awk '{print $1}' "${TMP_DIR}/${ARCHIVE}.sha256")
		actual=$(shasum -a 256 "${TMP_DIR}/${ARCHIVE}" | awk '{print $1}')
		[ "$expected" = "$actual" ] || die "checksum verification failed"
	else
		echo "warning: no sha256sum/shasum available, skipping checksum verification" >&2
	fi
else
	echo "warning: no .sha256 published for this release, skipping checksum verification" >&2
fi

unzip -q -o "${TMP_DIR}/${ARCHIVE}" -d "${TMP_DIR}/unpacked" || die "cannot extract ${ARCHIVE}"

BIN_PATH=""
for candidate in "${TMP_DIR}/unpacked/${BINARY}" "${TMP_DIR}/unpacked/${BINARY}.exe"; do
	if [ -f "$candidate" ]; then
		BIN_PATH="$candidate"
		break
	fi
done
[ -n "$BIN_PATH" ] || die "archive does not contain a ${BINARY} binary"

mkdir -p "$INSTALL_DIR"
if [ -w "$INSTALL_DIR" ]; then
	# install(1) applies -m on Linux/macOS, but some environments (MSYS, certain
	# container filesystems) silently drop the mode, so the exec bit is set
	# explicitly afterwards instead of trusting it.
	if command -v install >/dev/null 2>&1 &&
		install -m 0755 "$BIN_PATH" "${INSTALL_DIR}/${BINARY}" 2>/dev/null; then
		:
	else
		cp "$BIN_PATH" "${INSTALL_DIR}/${BINARY}" || die "cannot copy the binary to ${INSTALL_DIR}"
	fi
	chmod 0755 "${INSTALL_DIR}/${BINARY}" || die "cannot make ${INSTALL_DIR}/${BINARY} executable"
else
	die "${INSTALL_DIR} is not writable; re-run with sudo or set INSTALL_DIR"
fi

echo "installed ${INSTALL_DIR}/${BINARY}"
"${INSTALL_DIR}/${BINARY}" version || true
cat <<EOF

Next steps:
  1. install the configuration and assets:
       sudo mkdir -p /etc/XrayX && sudo cp config.yml dns.json route.json /etc/XrayX/
  2. start it:
       ${INSTALL_DIR}/${BINARY} --config /etc/XrayX/config.yml
  3. optional status endpoint (config.yml):
       Observability:
         Listen: 127.0.0.1:8081
EOF
