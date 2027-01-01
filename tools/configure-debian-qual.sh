#!/bin/bash
# Configure a CMake build directory for formal Debian 13 release qualification
# using the exact dpkg-buildflags, hardening, reproducible, and install layout
# settings applied by debian/rules (dh_auto_configure --buildsystem=cmake).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
BUILD_DIR="build-deb-qual"
GO_ARG=""
UI_TESTS=0

usage() {
  cat <<'EOF'
Usage: tools/configure-debian-qual.sh [options]
  --build DIR     CMake build directory (default: build-deb-qual)
  --go PATH       Explicit Go 1.27.5+ binary (overrides GO_EXECUTABLE / PATH / /usr/local/go/bin/go)
  --ui-tests      Also enable Node.js Studio UI tests (-DRESOMATCHA_UI_TESTS=ON)
  -h, --help      Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --build)
      [[ $# -ge 2 ]] || { echo "error: --build requires a directory" >&2; exit 2; }
      BUILD_DIR="$2"; shift 2 ;;
    --go)
      [[ $# -ge 2 ]] || { echo "error: --go requires a path" >&2; exit 2; }
      GO_ARG="$2"; shift 2 ;;
    --ui-tests) UI_TESTS=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "error: unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

for tool in cmake dpkg-buildflags dpkg-architecture; do
  command -v "$tool" >/dev/null 2>&1 || {
    echo "error: required Debian build tool not found: $tool (install cmake and dpkg-dev)" >&2
    exit 1
  }
done

check_go_version() {
  local bin="$1"
  [[ -x "$bin" ]] || return 1
  local ver
  ver=$(GOTOOLCHAIN=local "$bin" env GOVERSION 2>/dev/null || true)
  case "$ver" in
    go1.27.[5-9]*|go1.27.[1-9][0-9]*|go1.2[89]*|go1.[3-9][0-9]*|go[2-9].*) return 0 ;;
    *) return 1 ;;
  esac
}

RESOLVED_GO=""
if [[ -n "$GO_ARG" ]]; then
  if ! check_go_version "$GO_ARG"; then
    echo "error: --go $GO_ARG is missing or older than Go 1.27.5 (GOTOOLCHAIN=local)" >&2
    exit 1
  fi
  RESOLVED_GO="$GO_ARG"
elif [[ -n "${GO_EXECUTABLE:-}" ]]; then
  if ! check_go_version "$GO_EXECUTABLE"; then
    echo "error: GO_EXECUTABLE=$GO_EXECUTABLE is missing or older than Go 1.27.5 (GOTOOLCHAIN=local)" >&2
    exit 1
  fi
  RESOLVED_GO="$GO_EXECUTABLE"
elif path_go=$(command -v go 2>/dev/null || true) && [[ -n "$path_go" ]] && check_go_version "$path_go"; then
  RESOLVED_GO="$path_go"
elif check_go_version /usr/local/go/bin/go; then
  RESOLVED_GO="/usr/local/go/bin/go"
else
  echo "error: Go 1.27.5+ is required offline (Debian 13 apt ships Go 1.24). Install Go 1.27.5+ to /usr/local/go, prepend it to PATH, or pass --go /path/to/go." >&2
  exit 1
fi

export CGO_ENABLED=0
export GOTOOLCHAIN=local
export GOPROXY=off
export GOSUMDB=off

if [[ -z "${SOURCE_DATE_EPOCH:-}" ]] && command -v dpkg-parsechangelog >/dev/null 2>&1; then
  SOURCE_DATE_EPOCH=$(dpkg-parsechangelog -l "$ROOT/debian/changelog" -S Timestamp)
  export SOURCE_DATE_EPOCH
fi

export DEB_BUILD_MAINT_OPTIONS="hardening=+all reproducible=+all"
eval "$(dpkg-buildflags --export=sh)"
export CFLAGS="${CFLAGS:-} ${CPPFLAGS:-}"
export CXXFLAGS="${CXXFLAGS:-} ${CPPFLAGS:-}"

MULTIARCH=$(dpkg-architecture -qDEB_HOST_MULTIARCH)
EXTRA_ARGS=()
if [[ "$UI_TESTS" -eq 1 ]]; then
  EXTRA_ARGS+=(-DRESOMATCHA_UI_TESTS=ON)
fi

cmake -S "$ROOT" -B "$BUILD_DIR" \
  -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_SKIP_RPATH=ON \
  -DCMAKE_INSTALL_PREFIX=/usr \
  -DCMAKE_INSTALL_LIBDIR="lib/${MULTIARCH}" \
  -DCMAKE_INSTALL_LIBEXECDIR=libexec/resomatcha \
  -DCMAKE_MODULE_LINKER_FLAGS="${LDFLAGS:-}" \
  -DRESOMATCHA_LV2_DIR=lib/lv2 \
  -DRESOMATCHA_AUDIO_CTL_EXEC_PATH=/usr/libexec/resomatcha/resomatcha-audio-ctl \
  -DRESOMATCHA_INSTALL_PIPEDAL_HELPER=ON \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON \
  -DRESOMATCHA_FULL_VALIDATION=ON \
  -DGO_EXECUTABLE="$RESOLVED_GO" \
  "${EXTRA_ARGS[@]}"
