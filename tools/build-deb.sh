#!/bin/bash
# Build non-native (3.0 quilt) Debian packages and full-install tarball offline.
# Stages both upstream and debian/ files strictly from tools/source-files.txt,
# builds and verifies all artifacts inside a sibling staging directory on the
# output filesystem, and publishes atomically as a single directory rename only
# after all checks pass.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUTPUT=""
HOST_ARCH=""
BUILD_SOURCE=0
NOCHECK=0
RELEASE_MODE=0
QUAL_REPORT=""
REVISION_OVERRIDE=""
SUITE_LABEL="debian13"

usage() {
  cat <<'EOF'
Usage: tools/build-deb.sh --output DIR [options]
  --output DIR                   Fresh output directory (must not exist or must be empty)
  --arch ARCH                    Target Debian arch (default: dpkg --print-architecture)
  --source                       Also emit Debian source package (.dsc, .orig.tar.gz, .debian.tar.xz)
  --nocheck                      Set DEB_BUILD_OPTIONS=nocheck (automatically enabled on cross-build)
  --revision REV                 Override Debian revision in a temporary build copy (e.g. 1.0.0-2 for upgrade tests)
  --release                      Mark output as formal release (requires --qualification-report with PASS)
  --qualification-report PATH    Path to tools/qualify.py report.json (required with --release)
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --output)
      [[ $# -ge 2 ]] || { echo "error: --output requires a directory" >&2; exit 2; }
      OUTPUT="$2"; shift 2 ;;
    --arch)
      [[ $# -ge 2 ]] || { echo "error: --arch requires an architecture" >&2; exit 2; }
      HOST_ARCH="$2"; shift 2 ;;
    --source) BUILD_SOURCE=1; shift ;;
    --nocheck) NOCHECK=1; shift ;;
    --revision)
      [[ $# -ge 2 ]] || { echo "error: --revision requires a version" >&2; exit 2; }
      REVISION_OVERRIDE="$2"; shift 2 ;;
    --release) RELEASE_MODE=1; shift ;;
    --qualification-report)
      [[ $# -ge 2 ]] || { echo "error: --qualification-report requires a path" >&2; exit 2; }
      QUAL_REPORT="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ -n "$OUTPUT" ]] || { echo "error: --output is required" >&2; exit 2; }
if [[ "$RELEASE_MODE" -eq 1 && -z "$QUAL_REPORT" ]]; then
  echo "error: --release requires --qualification-report PATH" >&2
  exit 2
fi
if [[ -n "$QUAL_REPORT" && ! -f "$QUAL_REPORT" ]]; then
  echo "error: qualification report not found: $QUAL_REPORT" >&2
  exit 2
fi

BUILD_ARCH=$(dpkg --print-architecture)
if [[ -z "$HOST_ARCH" ]]; then
  HOST_ARCH="$BUILD_ARCH"
fi
if [[ "$HOST_ARCH" != "$BUILD_ARCH" ]]; then
  NOCHECK=1
fi

UPSTREAM_VER=$(sed -n 's/^set(RESOMATCHA_RELEASE_LABEL "\([^"]*\)").*/\1/p' "$ROOT/CMakeLists.txt")
[[ -n "$UPSTREAM_VER" ]] || { echo "error: cannot parse RESOMATCHA_RELEASE_LABEL" >&2; exit 1; }

if [[ -n "$REVISION_OVERRIDE" ]]; then
  DEB_VER="$REVISION_OVERRIDE"
else
  DEB_VER=$(dpkg-parsechangelog -l "$ROOT/debian/changelog" -S Version)
fi
if [[ "${DEB_VER%%-*}" != "$UPSTREAM_VER" ]]; then
  echo "error: changelog upstream version (${DEB_VER%%-*}) != CMake version ($UPSTREAM_VER)" >&2
  exit 1
fi

SOURCE_DATE_EPOCH=$(dpkg-parsechangelog -l "$ROOT/debian/changelog" -S Timestamp)
export SOURCE_DATE_EPOCH

# Pre-flight offline Go 1.27.5+ check (Debian 13 apt ships Go 1.24).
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
if [[ -n "${GO_EXECUTABLE:-}" ]]; then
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
  echo "error: Go 1.27.5+ is required offline (Debian 13 apt ships Go 1.24). Install Go 1.27.5+ to /usr/local/go, prepend it to PATH, or set GO_EXECUTABLE=/path/to/go." >&2
  exit 1
fi
GO_EXECUTABLE="$RESOLVED_GO"

# Verify formal qualification report upfront against target arch, source tree, and timing evidence.
# Full ELF/timing/SHA-256/overlap release verification runs via tools/package.py on the sibling
# staging directory BEFORE atomic publication to --output.
if [[ "$RELEASE_MODE" -eq 1 ]]; then
  command -v python3 >/dev/null 2>&1 || { echo "error: --release requires python3 for tools/package.py release verification" >&2; exit 1; }
  python3 "$ROOT/tools/package.py" --check-report "$QUAL_REPORT" --arch "$HOST_ARCH"
fi

# Normalize --output into (OUT_PARENT, OUT_BASE) so staging lives in a sibling directory
# on the same filesystem and final publication is a single atomic directory rename.
OUT_RAW="$OUTPUT"
while [[ "$OUT_RAW" != "/" && "$OUT_RAW" == */ ]]; do
  OUT_RAW="${OUT_RAW%/}"
done
if [[ -z "$OUT_RAW" || "$OUT_RAW" == "/" || "$OUT_RAW" == "." || "$OUT_RAW" == ".." ]]; then
  echo "error: invalid output directory path: $OUTPUT" >&2
  exit 1
fi
OUT_BASE=$(basename "$OUT_RAW")
OUT_PARENT_RAW=$(dirname "$OUT_RAW")
if [[ -z "$OUT_BASE" || "$OUT_BASE" == "." || "$OUT_BASE" == ".." ]]; then
  echo "error: invalid output directory name: $OUTPUT" >&2
  exit 1
fi
if [[ -L "$OUT_RAW" ]]; then
  echo "error: output path must not be a symlink: $OUTPUT" >&2
  exit 1
fi
if [[ -e "$OUT_RAW" && ! -d "$OUT_RAW" ]]; then
  echo "error: output path exists and is not a directory: $OUTPUT" >&2
  exit 1
fi

mkdir -p "$OUT_PARENT_RAW"
OUT_PARENT=$(cd "$OUT_PARENT_RAW" && pwd)
OUT_ABS="$OUT_PARENT/$OUT_BASE"

# Serialize concurrent build-deb.sh invocations by the same UID targeting the
# same output directory using a kernel-released flock inside a verified
# user-private 0700 directory (independent of TMPDIR and never placed directly
# in shared /tmp or beside --output).
# Scope: flock serializes same-UID processes (including across different TMPDIRs
# or shells with/without XDG_RUNTIME_DIR when /run/user/$uid exists). Cross-UID
# concurrent publication to the same path is still prevented from clobbering by
# kernel-atomic renameat2(RENAME_NOREPLACE) / rename(2) ENOTEMPTY at commit time.
resolve_lock_dir() {
  local uid cand pmode puid run_dir
  uid=$(id -u)
  local -a candidates=()
  for run_dir in "${XDG_RUNTIME_DIR:-}" "/run/user/${uid}"; do
    if [[ -n "$run_dir" && "$run_dir" == /* && ! -L "$run_dir" && -d "$run_dir" ]]; then
      puid=$(stat -c '%u' "$run_dir" 2>/dev/null || echo -1)
      pmode=$((0$(stat -c '%a' "$run_dir" 2>/dev/null || echo 777)))
      if [[ "$puid" -eq "$uid" && $((pmode & 0077)) -eq 0 ]]; then
        candidates+=("${run_dir}/resomatcha-build-deb")
        break
      fi
    fi
  done
  if [[ -n "${HOME:-}" && "${HOME}" == /* && ! -L "${HOME}" && -d "${HOME}" ]]; then
    candidates+=("${HOME}/.cache/resomatcha-build-deb")
  fi
  candidates+=("/tmp/resomatcha-build-deb-${uid}")

  for cand in "${candidates[@]}"; do
    local old_umask
    old_umask=$(umask)
    umask 0077
    mkdir -p -m 0700 "$cand" 2>/dev/null || true
    umask "$old_umask"
    if [[ ! -L "$cand" && -d "$cand" ]]; then
      puid=$(stat -c '%u' "$cand" 2>/dev/null || echo -1)
      pmode=$((0$(stat -c '%a' "$cand" 2>/dev/null || echo 777)))
      if [[ "$puid" -eq "$uid" && $((pmode & 0077)) -eq 0 ]]; then
        printf '%s\n' "$cand"
        return 0
      fi
    fi
  done
  return 1
}

LOCK_DIR=$(resolve_lock_dir) || {
  echo "error: failed to create a safe user-private 0700 lock directory" >&2
  exit 1
}
OUT_DEV_INO=$(stat -c '%d:%i' "$OUT_PARENT")
LOCK_KEY=$(printf '%s/%s' "$OUT_DEV_INO" "$OUT_BASE" | sha256sum | awk '{print $1}')
LOCK_FILE="${LOCK_DIR}/pub-${LOCK_KEY}.lock"
if [[ -L "$LOCK_FILE" ]]; then
  echo "error: refusing symlink lockfile: $LOCK_FILE" >&2
  exit 1
fi
old_lock_umask=$(umask)
umask 0077
exec 9>"$LOCK_FILE"
umask "$old_lock_umask"
if ! flock -n 9; then
  echo "error: another build-deb.sh process is already publishing to $OUT_ABS" >&2
  exit 1
fi

# Re-check target under the lock before doing any build work.
if [[ -L "$OUT_ABS" ]]; then
  echo "error: output path must not be a symlink: $OUT_ABS" >&2
  exit 1
fi
if [[ -e "$OUT_ABS" && ! -d "$OUT_ABS" ]]; then
  echo "error: output path exists and is not a directory: $OUT_ABS" >&2
  exit 1
fi
OUTPUT_PREEXISTED=0
if [[ -d "$OUT_ABS" ]]; then
  OUTPUT_PREEXISTED=1
  if [[ -n "$(ls -A "$OUT_ABS")" ]]; then
    echo "error: output directory is not empty: $OUT_ABS" >&2
    exit 1
  fi
fi

WORK=""
STAGE=""
CLEANUP_DONE=0

# cleanup NEVER touches $OUT_ABS: once the atomic rename moves $STAGE -> $OUT_ABS,
# $STAGE no longer exists, so a signal right after rename cannot harm published files,
# and a signal right before rename cleans up only $STAGE and $WORK.
cleanup() {
  if [[ "$CLEANUP_DONE" -eq 1 ]]; then
    return
  fi
  CLEANUP_DONE=1
  if [[ -n "$STAGE" && -d "$STAGE" ]]; then
    rm -rf "$STAGE" 2>/dev/null || true
  fi
  if [[ -n "$WORK" && -d "$WORK" ]]; then
    rm -rf "$WORK" 2>/dev/null || true
  fi
}

on_signal() {
  local sig="$1"
  local rc="$2"
  echo "error: build-deb.sh interrupted by SIG${sig}; cleaned up staging artifacts" >&2
  cleanup
  exit "$rc"
}

trap cleanup EXIT
trap 'on_signal HUP 129' HUP
trap 'on_signal INT 130' INT
trap 'on_signal TERM 143' TERM

# Sibling staging directory on the exact same filesystem as $OUT_ABS.
# Created before probing mv so the probe validates the actual output filesystem
# and cleanup/signal traps remove it cleanly on any failure or interruption.
STAGE=$(mktemp -d "$OUT_PARENT/.${OUT_BASE}.stage.XXXXXXXX")

# Empirically verify atomic no-replace directory publish support upfront on the
# output filesystem when creating a new output directory, rather than relying on
# fragile `mv --help` scraping or probing a different TMPDIR filesystem.
probe_mv_noreplace() {
  local pdir="$1/.mv-probe"
  mkdir -p "$pdir/src" "$pdir/dst"
  printf 'ok\n' > "$pdir/src/marker"
  if mv -T --update=none-fail -- "$pdir/src" "$pdir/dst" 2>/dev/null; then
    rm -rf "$pdir"
    return 1
  fi
  if [[ ! -f "$pdir/src/marker" || ! -d "$pdir/dst" ]]; then
    rm -rf "$pdir"
    return 1
  fi
  if ! mv -T --update=none-fail -- "$pdir/src" "$pdir/dst2" 2>/dev/null; then
    rm -rf "$pdir"
    return 1
  fi
  if [[ ! -f "$pdir/dst2/marker" || -e "$pdir/src" ]]; then
    rm -rf "$pdir"
    return 1
  fi
  rm -rf "$pdir"
  return 0
}
if [[ "$OUTPUT_PREEXISTED" -eq 0 ]]; then
  if ! probe_mv_noreplace "$STAGE"; then
    echo "error: mv -T --update=none-fail (GNU coreutils >= 9.5) is required for atomic no-replace publication on $OUT_PARENT" >&2
    exit 1
  fi
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/resomatcha-deb.XXXXXXXX")

SRC_DIR="$WORK/resomatcha-${UPSTREAM_VER}"
mkdir -p "$SRC_DIR"

ALLOWLIST="$ROOT/tools/source-files.txt"
if [[ -L "$ALLOWLIST" || ! -f "$ALLOWLIST" ]]; then
  echo "error: source allowlist missing or unsafe: $ALLOWLIST" >&2
  exit 1
fi

stage_allowlist_file() {
  local rel="$1"
  if [[ -z "$rel" || "$rel" == /* || "$rel" == */ || "$rel" == *\\* || "$rel" == *"//"* ]]; then
    echo "error: invalid path in tools/source-files.txt: $rel" >&2
    exit 1
  fi
  case "/$rel/" in
    */./*|*/../*)
      echo "error: unsafe path component in tools/source-files.txt: $rel" >&2
      exit 1
      ;;
  esac
  local cur="$ROOT"
  local seg
  local saved_ifs="$IFS"
  IFS='/'
  for seg in $rel; do
    cur="$cur/$seg"
    if [[ -L "$cur" ]]; then
      IFS="$saved_ifs"
      echo "error: symlink not allowed in allowlisted source path: $rel" >&2
      exit 1
    fi
  done
  IFS="$saved_ifs"
  if [[ ! -f "$ROOT/$rel" ]]; then
    echo "error: missing or non-regular file in tools/source-files.txt: $rel" >&2
    exit 1
  fi
  if [[ -e "$SRC_DIR/$rel" ]]; then
    echo "error: duplicate entry in tools/source-files.txt: $rel" >&2
    exit 1
  fi
  mkdir -p "$SRC_DIR/$(dirname "$rel")"
  cp -p "$ROOT/$rel" "$SRC_DIR/$rel"
}

# Pass 1: stage tracked upstream files (excluding debian/*) strictly from tools/source-files.txt.
UPSTREAM_COUNT=0
while IFS= read -r rel; do
  [[ -n "$rel" ]] || continue
  case "$rel" in
    debian/*) continue ;;
  esac
  stage_allowlist_file "$rel"
  UPSTREAM_COUNT=$((UPSTREAM_COUNT + 1))
done < "$ALLOWLIST"

if [[ "$UPSTREAM_COUNT" -eq 0 ]]; then
  echo "error: no upstream files staged from tools/source-files.txt" >&2
  exit 1
fi

# Build deterministic orig.tar.gz for 3.0 (quilt) source format (upstream files only).
ORIG_TAR="$WORK/resomatcha_${UPSTREAM_VER}.orig.tar.gz"
tar --sort=name \
  --mtime="@${SOURCE_DATE_EPOCH}" \
  --owner=0 --group=0 --numeric-owner \
  -C "$WORK" \
  -cf - "resomatcha-${UPSTREAM_VER}" | gzip -n -9 > "$ORIG_TAR"

# Pass 2: stage debian/* files strictly from tools/source-files.txt (never copy untracked files).
DEBIAN_COUNT=0
while IFS= read -r rel; do
  [[ -n "$rel" ]] || continue
  case "$rel" in
    debian/*)
      stage_allowlist_file "$rel"
      DEBIAN_COUNT=$((DEBIAN_COUNT + 1))
      ;;
  esac
done < "$ALLOWLIST"

if [[ "$DEBIAN_COUNT" -eq 0 ]]; then
  echo "error: no debian/ files staged from tools/source-files.txt" >&2
  exit 1
fi

for req_deb in debian/control debian/rules debian/changelog debian/copyright debian/source/format; do
  if [[ ! -f "$SRC_DIR/$req_deb" ]]; then
    echo "error: required Debian packaging file missing from tools/source-files.txt: $req_deb" >&2
    exit 1
  fi
done
chmod 0755 "$SRC_DIR/debian/rules"

if [[ -n "$REVISION_OVERRIDE" ]]; then
  {
    echo "resomatcha (${DEB_VER}) trixie; urgency=medium"
    echo ""
    echo "  * Local test revision ${DEB_VER}."
    echo ""
    echo " -- ResoMatcha Contributors <resomatcha@users.noreply.github.com>  Wed, 30 Dec 2026 12:00:01 +0000"
    echo ""
    cat "$SRC_DIR/debian/changelog"
  } > "$SRC_DIR/debian/changelog.new"
  mv "$SRC_DIR/debian/changelog.new" "$SRC_DIR/debian/changelog"
fi

BUILD_FLAGS=(-us -uc)
if [[ "$BUILD_SOURCE" -eq 1 && "$HOST_ARCH" == "$BUILD_ARCH" ]]; then
  : # full source + binary build
else
  BUILD_FLAGS+=(-b)
fi
if [[ "$HOST_ARCH" != "$BUILD_ARCH" ]]; then
  BUILD_FLAGS+=(-a "$HOST_ARCH")
fi

BUILD_ENV=(
  env
  CGO_ENABLED=0
  GOTOOLCHAIN=local
  GOPROXY=off
  GOSUMDB=off
  SOURCE_DATE_EPOCH="$SOURCE_DATE_EPOCH"
)
if [[ "$NOCHECK" -eq 1 ]]; then
  BUILD_ENV+=(DEB_BUILD_OPTIONS="nocheck")
fi
if [[ -n "${GO_EXECUTABLE:-}" ]]; then
  BUILD_ENV+=(GO_EXECUTABLE="$GO_EXECUTABLE")
fi

(
  cd "$SRC_DIR"
  "${BUILD_ENV[@]}" dpkg-buildpackage "${BUILD_FLAGS[@]}"
)

DEBS=(
  "resomatcha-lv2_${DEB_VER}_${HOST_ARCH}.deb"
  "resomatcha-tools_${DEB_VER}_${HOST_ARCH}.deb"
  "resomatcha-studio_${DEB_VER}_${HOST_ARCH}.deb"
  "resomatcha-pipedal_${DEB_VER}_${HOST_ARCH}.deb"
)

for deb in "${DEBS[@]}"; do
  [[ -f "$WORK/$deb" ]] || { echo "error: expected deb missing: $deb" >&2; exit 1; }
  cp "$WORK/$deb" "$STAGE/$deb"
done

if [[ "$BUILD_SOURCE" -eq 1 && "$HOST_ARCH" == "$BUILD_ARCH" ]]; then
  orig_base=$(basename "$ORIG_TAR")
  cp "$ORIG_TAR" "$STAGE/$orig_base"
  shopt -s nullglob
  for src_art in "$WORK"/resomatcha_"${DEB_VER}"*; do
    [[ -f "$src_art" ]] || continue
    base=$(basename "$src_art")
    [[ "$base" == "$orig_base" ]] && continue
    cp "$src_art" "$STAGE/$base"
  done
  shopt -u nullglob
fi

# Assemble reproducible full-install archive containing the 4 debs + internal SHA256SUMS.
if [[ "$RELEASE_MODE" -eq 1 ]]; then
  BUNDLE_STEM="resomatcha-v${UPSTREAM_VER}-${SUITE_LABEL}-${HOST_ARCH}"
else
  BUNDLE_STEM="resomatcha-v${UPSTREAM_VER}-${SUITE_LABEL}-${HOST_ARCH}-unqualified"
fi
BUNDLE_STAGE="$WORK/bundle/$BUNDLE_STEM"
mkdir -p "$BUNDLE_STAGE"
for deb in "${DEBS[@]}"; do
  cp "$STAGE/$deb" "$BUNDLE_STAGE/$deb"
done
(cd "$BUNDLE_STAGE" && sha256sum "${DEBS[@]}" > SHA256SUMS)

TAR_NAME="${BUNDLE_STEM}.tar.gz"
tar --sort=name \
  --mtime="@${SOURCE_DATE_EPOCH}" \
  --owner=0 --group=0 --numeric-owner \
  -C "$WORK/bundle" \
  -cf - "$BUNDLE_STEM" | gzip -n -9 > "$STAGE/$TAR_NAME"

(
  cd "$STAGE"
  sha256sum "${DEBS[@]}" "$TAR_NAME" > SHA256SUMS
)

# Verify formal release artifacts IN STAGE before publishing anything to $OUT_ABS.
if [[ "$RELEASE_MODE" -eq 1 ]]; then
  python3 "$ROOT/tools/package.py" \
    --verify-deb-release "$STAGE" \
    --arch "$HOST_ARCH" \
    --report "$QUAL_REPORT"
fi

# Prepare final directory permissions before atomic directory swap.
if [[ "$OUTPUT_PREEXISTED" -eq 1 ]]; then
  if [[ -L "$OUT_ABS" || ! -d "$OUT_ABS" ]]; then
    echo "error: pre-existing output directory changed type before publish: $OUT_ABS" >&2
    exit 1
  fi
  if [[ -n "$(ls -A "$OUT_ABS")" ]]; then
    echo "error: output directory became non-empty before publish; refusing to overwrite: $OUT_ABS" >&2
    exit 1
  fi
  chmod --reference="$OUT_ABS" "$STAGE"
  # Atomic directory replacement via rename(2): if another process populated $OUT_ABS or
  # replaced it with a file/symlink, rename(2) fails atomically with ENOTEMPTY/ENOTDIR.
  mv -T -- "$STAGE" "$OUT_ABS"
else
  if [[ -e "$OUT_ABS" || -L "$OUT_ABS" ]]; then
    echo "error: output path was created concurrently before publish; refusing to overwrite: $OUT_ABS" >&2
    exit 1
  fi
  umask_oct=$(umask)
  chmod "$(printf '%04o' $(( 0777 & ~8#$umask_oct )))" "$STAGE"
  # Atomic no-replace directory publish (verified upfront by probe_mv_noreplace):
  # GNU coreutils >= 9.5 uses renameat2(RENAME_NOREPLACE) with --update=none-fail.
  mv -T --update=none-fail -- "$STAGE" "$OUT_ABS"
fi

# Atomic commit complete: $STAGE no longer exists; cleanup() only removes $WORK.
STAGE=""

echo "Built packages in $OUT_ABS:"
cat "$OUT_ABS/SHA256SUMS"
