#!/bin/bash
# Source-tree helper to safely remove ResoMatcha binaries and LV2 bundles installed
# via `cmake --install`, scoped by prefix and component while never deleting
# dpkg-managed files, unrelated plugins, user data, unknown LV2 files, or
# administrator configuration.
set -euo pipefail

PROG="uninstall"
ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=deploy/lib/common.sh
. "$ROOT/deploy/lib/common.sh"

PREFIX="/usr/local"
LV2_DIR=""
LIBEXEC_DIR="libexec/resomatcha"
DRY_RUN=0
COMPONENTS=()

usage() {
  cat <<'EOF'
Usage: deploy/uninstall.sh [options]

Remove source-installed ResoMatcha files without touching user profiles,
/etc/resomatcha/studio.conf, systemd units, sudoers, unknown files inside
ResoMatcha.lv2, or dpkg-owned files.

Options:
  --prefix DIR         Installation prefix (default: /usr/local; e.g. "$HOME/.local")
  --lv2-dir DIR        Explicit LV2 directory (default: <prefix>/lib/lv2; e.g. "$HOME/.lv2")
  --libexec-dir DIR    Libexec subdirectory relative to prefix (default: libexec/resomatcha)
  --component NAME     Component to remove: LV2, CLI, Studio, PiPedal, or all
                       (repeatable or comma-separated; default: all)
  --dry-run            Show files that would be removed and any blocking conditions without deleting
  -h, --help           Show this help message and exit
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --prefix)
      [[ $# -ge 2 ]] || die "--prefix requires a directory"
      PREFIX="$2"; shift 2 ;;
    --lv2-dir)
      [[ $# -ge 2 ]] || die "--lv2-dir requires a directory"
      LV2_DIR="$2"; shift 2 ;;
    --libexec-dir)
      [[ $# -ge 2 ]] || die "--libexec-dir requires a directory"
      LIBEXEC_DIR="$2"; shift 2 ;;
    --component)
      [[ $# -ge 2 ]] || die "--component requires a value"
      IFS=',' read -r -a _parts <<< "$2"
      COMPONENTS+=("${_parts[@]}")
      shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

normalize_abs_dir() {
  local raw="$1"
  local label="$2"
  while [[ "$raw" != "/" && "$raw" == */ ]]; do
    raw="${raw%/}"
  done
  [[ -n "$raw" && "$raw" == /* && "$raw" != "/" ]] || die "$label must be a non-root absolute path: $1"
  case "/$raw/" in
    */./*|*/../*) die "$label must not contain '.' or '..' segments: $1" ;;
  esac
  [[ ! -L "$raw" ]] || die "refusing symlink $label: $raw"
  printf '%s\n' "$raw"
}

PREFIX=$(normalize_abs_dir "$PREFIX" "--prefix")
if [[ -n "$LV2_DIR" ]]; then
  LV2_DIR=$(normalize_abs_dir "$LV2_DIR" "--lv2-dir")
else
  LV2_DIR="$PREFIX/lib/lv2"
fi

if [[ "$LIBEXEC_DIR" == /* ]]; then
  LIBEXEC_ABS=$(normalize_abs_dir "$LIBEXEC_DIR" "--libexec-dir")
else
  LIBEXEC_ABS=$(normalize_abs_dir "$PREFIX/$LIBEXEC_DIR" "--libexec-dir")
fi

if [[ "${#COMPONENTS[@]}" -eq 0 ]]; then
  COMPONENTS=(all)
fi

DO_LV2=0
DO_CLI=0
DO_STUDIO=0
DO_PIPEDAL=0
for comp in "${COMPONENTS[@]}"; do
  case "$comp" in
    all|ALL) DO_LV2=1; DO_CLI=1; DO_STUDIO=1; DO_PIPEDAL=1 ;;
    LV2|lv2) DO_LV2=1 ;;
    CLI|cli) DO_CLI=1 ;;
    Studio|studio) DO_STUDIO=1 ;;
    PiPedal|pipedal) DO_PIPEDAL=1 ;;
    *) die "unknown component '$comp' (expected LV2, CLI, Studio, PiPedal, or all)" ;;
  esac
done

BLOCKERS=()
add_blocker() {
  BLOCKERS+=("$1")
}

# Pre-flight checks MUST complete BEFORE any file removal starts.
# 1. /usr/local Studio, CLI, or PiPedal removal: guard against active service
#    AND unresolved recording recovery state (even when the service is stopped).
if [[ "$PREFIX" == "/usr/local" && ( "$DO_CLI" -eq 1 || "$DO_STUDIO" -eq 1 || "$DO_PIPEDAL" -eq 1 ) ]]; then
  st_rc=0
  st_err=""
  st_err=$(systemd_unit_active_state resomatcha-studio.service 2>&1) || st_rc=$?
  if [[ "$st_rc" -eq 0 ]]; then
    add_blocker "resomatcha-studio.service is active. Stop the service (or run 'sudo bash deploy/studio-service.sh uninstall') before removing /usr/local binaries."
  elif [[ "$st_rc" -ne 1 ]]; then
    add_blocker "cannot verify resomatcha-studio.service state (${st_err:-unexpected systemctl error}); refusing to remove /usr/local binaries."
  fi

  rec_msg=""
  if ! rec_msg=$(inspect_pending_recovery); then
    add_blocker "$rec_msg"
  fi
fi

# 2. Removing CLI alone while Studio is still installed in the same prefix would
#    leave Studio broken without its required internal resomatcha-dsp helper.
if [[ "$DO_CLI" -eq 1 && "$DO_STUDIO" -eq 0 ]]; then
  studio_bin="$PREFIX/bin/resomatcha-studio"
  if [[ -e "$studio_bin" || -L "$studio_bin" ]]; then
    if ! is_dpkg_owned "$studio_bin"; then
      add_blocker "cannot remove CLI alone while $studio_bin is installed (Studio depends on $LIBEXEC_ABS/resomatcha-dsp). Remove both with '--component CLI,Studio' or remove Studio first."
    fi
  fi
fi

# Validate LV2 bundle path type before touching anything.
LV2_BUNDLE="$LV2_DIR/ResoMatcha.lv2"
LV2_KNOWN_FILES=("manifest.ttl" "plugin.ttl" "resomatcha.so")
if [[ "$DO_LV2" -eq 1 && ( -e "$LV2_BUNDLE" || -L "$LV2_BUNDLE" ) ]]; then
  if [[ -L "$LV2_BUNDLE" || ! -d "$LV2_BUNDLE" ]]; then
    add_blocker "refusing non-directory or symlink LV2 bundle path: $LV2_BUNDLE"
  else
    for _kf in "${LV2_KNOWN_FILES[@]}"; do
      _kp="$LV2_BUNDLE/$_kf"
      if [[ -L "$_kp" || ( -e "$_kp" && ! -f "$_kp" ) ]]; then
        add_blocker "refusing symlink or non-regular file inside LV2 bundle: $_kp"
      fi
    done
  fi
fi

# Validate file-target paths are not unexpected directories before deleting anything.
_preflight_files=()
if [[ "$DO_CLI" -eq 1 ]]; then
  _preflight_files+=(
    "$PREFIX/bin/resomatcha"
    "$LIBEXEC_ABS/resomatcha-dsp"
    "$PREFIX/share/bash-completion/completions/resomatcha"
    "$PREFIX/share/zsh/vendor-completions/_resomatcha"
    "$PREFIX/share/fish/vendor_completions.d/resomatcha.fish"
  )
fi
if [[ "$DO_STUDIO" -eq 1 ]]; then
  _preflight_files+=("$PREFIX/bin/resomatcha-studio")
fi
if [[ "$DO_PIPEDAL" -eq 1 ]]; then
  _preflight_files+=("$LIBEXEC_ABS/resomatcha-audio-ctl")
fi
for _pf in "${_preflight_files[@]:-}"; do
  if [[ -n "$_pf" && -d "$_pf" && ! -L "$_pf" ]]; then
    add_blocker "refusing unexpected directory at file path: $_pf"
  fi
done

# Fail fast on real runs before deleting a single file.
if [[ "$DRY_RUN" -eq 0 && "${#BLOCKERS[@]}" -gt 0 ]]; then
  for _b in "${BLOCKERS[@]}"; do
    echo "$PROG: $_b" >&2
  done
  exit 1
fi

REMOVED=0
SKIPPED_DPKG=0

remove_file_if_unowned() {
  local target="$1"
  if [[ ! -e "$target" && ! -L "$target" ]]; then
    return 0
  fi
  if [[ -d "$target" && ! -L "$target" ]]; then
    die "refusing to remove unexpected directory at file path: $target"
  fi
  if is_dpkg_owned "$target"; then
    echo "Skipping dpkg-managed file: $target" >&2
    SKIPPED_DPKG=$((SKIPPED_DPKG + 1))
    return 0
  fi
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "[dry-run] rm -f $target"
  else
    rm -f "$target"
    echo "Removed: $target"
  fi
  REMOVED=$((REMOVED + 1))
}

remove_lv2_bundle() {
  local bundle="$LV2_BUNDLE"
  if [[ ! -e "$bundle" && ! -L "$bundle" ]]; then
    return 0
  fi
  if [[ -L "$bundle" || ! -d "$bundle" ]]; then
    return 0
  fi

  local kf kp
  local matched_known=()
  for kf in "${LV2_KNOWN_FILES[@]}"; do
    kp="$bundle/$kf"
    if [[ ! -e "$kp" && ! -L "$kp" ]]; then
      continue
    fi
    if [[ -L "$kp" || ! -f "$kp" ]]; then
      continue
    fi
    if is_dpkg_owned "$kp"; then
      echo "Skipping dpkg-managed file: $kp" >&2
      SKIPPED_DPKG=$((SKIPPED_DPKG + 1))
      continue
    fi
    matched_known+=("$kf")
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] rm -f $kp"
    else
      rm -f "$kp"
      echo "Removed: $kp"
    fi
    REMOVED=$((REMOVED + 1))
  done

  # Determine whether the bundle directory is (or will be) completely empty.
  local has_remaining=0
  local entry base is_matched mk
  while IFS= read -r -d '' entry; do
    base=$(basename "$entry")
    if [[ "$DRY_RUN" -eq 1 ]]; then
      is_matched=0
      for mk in "${matched_known[@]:-}"; do
        if [[ "$base" == "$mk" ]]; then
          is_matched=1
          break
        fi
      done
      if [[ "$is_matched" -eq 0 ]]; then
        has_remaining=1
        break
      fi
    else
      has_remaining=1
      break
    fi
  done < <(find "$bundle" -mindepth 1 -maxdepth 1 -print0)

  if [[ "$has_remaining" -eq 0 ]]; then
    if is_dpkg_owned "$bundle"; then
      echo "Skipping dpkg-managed directory: $bundle" >&2
      SKIPPED_DPKG=$((SKIPPED_DPKG + 1))
    elif [[ "$DRY_RUN" -eq 1 ]]; then
      echo "[dry-run] rmdir $bundle"
    else
      rmdir "$bundle"
      echo "Removed empty directory: $bundle"
    fi
  else
    echo "Preserved non-empty LV2 bundle directory (unknown or dpkg-managed entries remain): $bundle"
  fi
}

if [[ "$DO_LV2" -eq 1 ]]; then
  remove_lv2_bundle
fi

if [[ "$DO_CLI" -eq 1 ]]; then
  remove_file_if_unowned "$PREFIX/bin/resomatcha"
  remove_file_if_unowned "$LIBEXEC_ABS/resomatcha-dsp"
  remove_file_if_unowned "$PREFIX/share/bash-completion/completions/resomatcha"
  remove_file_if_unowned "$PREFIX/share/zsh/vendor-completions/_resomatcha"
  remove_file_if_unowned "$PREFIX/share/fish/vendor_completions.d/resomatcha.fish"
fi

if [[ "$DO_STUDIO" -eq 1 ]]; then
  remove_file_if_unowned "$PREFIX/bin/resomatcha-studio"
fi

if [[ "$DO_PIPEDAL" -eq 1 ]]; then
  remove_file_if_unowned "$LIBEXEC_ABS/resomatcha-audio-ctl"
fi

if [[ "$DRY_RUN" -eq 0 && ( "$DO_CLI" -eq 1 || "$DO_PIPEDAL" -eq 1 ) && -d "$LIBEXEC_ABS" && ! -L "$LIBEXEC_ABS" ]]; then
  if ! is_dpkg_owned "$LIBEXEC_ABS"; then
    rmdir "$LIBEXEC_ABS" 2>/dev/null || true
  fi
fi

if [[ "$DRY_RUN" -eq 1 ]]; then
  if [[ "${#BLOCKERS[@]}" -gt 0 ]]; then
    for _b in "${BLOCKERS[@]}"; do
      echo "[dry-run] BLOCKED: $_b" >&2
    done
    echo "Dry run complete ($REMOVED item(s) matched, $SKIPPED_DPKG dpkg-owned skipped, ${#BLOCKERS[@]} blocker(s) would prevent removal)."
    exit 1
  fi
  echo "Dry run complete ($REMOVED item(s) matched, $SKIPPED_DPKG dpkg-owned skipped)."
else
  echo "Done ($REMOVED item(s) removed, $SKIPPED_DPKG dpkg-owned skipped)."
fi
