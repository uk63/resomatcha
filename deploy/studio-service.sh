#!/bin/bash
# Source-tree helper for managing a manual /usr/local ResoMatcha Studio systemd
# service and optional PiPedal direct-recording integration without .deb packages.
# Not installed into /usr or Debian packages. On Debian 13, prefer apt/dpkg.
set -euo pipefail

PROG="studio-service"
ROOT=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=deploy/lib/common.sh
. "$ROOT/deploy/lib/common.sh"

STUDIO_BIN="/usr/local/bin/resomatcha-studio"
DSP_BIN="/usr/local/libexec/resomatcha/resomatcha-dsp"
AUDIO_CTL="/usr/local/libexec/resomatcha/resomatcha-audio-ctl"
CONF_DIR="/etc/resomatcha"
CONF_FILE="/etc/resomatcha/studio.conf"
UNIT_FILE="/etc/systemd/system/resomatcha-studio.service"
DROPIN_DIR="/etc/systemd/system/resomatcha-studio.service.d"
DROPIN_FILE="$DROPIN_DIR/10-pipedal.conf"
TMPFILES_STUDIO="/etc/tmpfiles.d/resomatcha-studio.conf"
TMPFILES_PIPEDAL="/etc/tmpfiles.d/resomatcha-pipedal.conf"
SUDOERS_DEST="/etc/sudoers.d/resomatcha-studio"
STAMP_DIR="/var/lib/resomatcha-manual"
STAMP_UNIT="$STAMP_DIR/unit.sha256"
STAMP_TMPFILES_STUDIO="$STAMP_DIR/tmpfiles-studio.sha256"
STAMP_DROPIN="$STAMP_DIR/dropin.sha256"
STAMP_TMPFILES_PIPEDAL="$STAMP_DIR/tmpfiles-pipedal.sha256"
STAMP_SUDOERS="$STAMP_DIR/sudoers.sha256"
MANUAL_SUDOERS_HEADER="# Manual /usr/local PiPedal recording rule (not managed by dpkg)."

TMP_FILES=()
TX_ACTIVE=0
TX_BACKUP_DIR=""
TX_CREATED_DROPIN_DIR=0
TX_TOUCHED_SYSTEMD=0
TX_RECORDS=()
VISUDO_FAILED=0
INVALID_STAMP_FOUND=0
STAT_CHECK_FAILED=0
PRESERVED_FILES=()

register_tmp() {
  TMP_FILES+=("$1")
}

restore_tx_record() {
  local rec="$1"
  local kind dest stamp mode backup_file backup_stamp
  IFS='|' read -r kind dest stamp mode backup_file backup_stamp <<< "$rec"
  local rc=0
  if [[ "$kind" == "create" ]]; then
    if [[ -e "$dest" || -L "$dest" ]]; then
      rm -f "$dest" || { echo "$PROG: ROLLBACK ERROR: failed to remove $dest" >&2; rc=1; }
    fi
    if [[ -n "$stamp" && ( -e "$stamp" || -L "$stamp" ) ]]; then
      rm -f "$stamp" || { echo "$PROG: ROLLBACK ERROR: failed to remove stamp $stamp" >&2; rc=1; }
    fi
  elif [[ "$kind" == "update" ]]; then
    if [[ -n "$backup_file" && -f "$backup_file" ]]; then
      local rb_tmp
      rb_tmp="$(dirname "$dest")/.$(basename "$dest").rb.$$"
      if cp "$backup_file" "$rb_tmp" && chown root:root "$rb_tmp" && chmod "$mode" "$rb_tmp" && mv -f "$rb_tmp" "$dest"; then
        rm -f "$backup_file" 2>/dev/null || true
      else
        rm -f "$rb_tmp" 2>/dev/null || true
        echo "$PROG: ROLLBACK ERROR: failed to restore $dest from $backup_file" >&2
        rc=1
      fi
    fi
    if [[ -n "$stamp" ]]; then
      if [[ -n "$backup_stamp" && -f "$backup_stamp" ]]; then
        local rbs_tmp
        rbs_tmp="$(dirname "$stamp")/.$(basename "$stamp").rb.$$"
        if cp "$backup_stamp" "$rbs_tmp" && chown root:root "$rbs_tmp" && chmod 0600 "$rbs_tmp" && mv -f "$rbs_tmp" "$stamp"; then
          rm -f "$backup_stamp" 2>/dev/null || true
        else
          rm -f "$rbs_tmp" 2>/dev/null || true
          echo "$PROG: ROLLBACK ERROR: failed to restore stamp $stamp from $backup_stamp" >&2
          rc=1
        fi
      elif [[ -e "$stamp" || -L "$stamp" ]]; then
        rm -f "$stamp" || { echo "$PROG: ROLLBACK ERROR: failed to clear stamp $stamp" >&2; rc=1; }
      fi
    fi
  fi
  return "$rc"
}

rollback_tx() {
  local rb_fail=0
  local i
  for (( i=${#TX_RECORDS[@]}-1; i>=0; i-- )); do
    if ! restore_tx_record "${TX_RECORDS[$i]}"; then
      rb_fail=1
    fi
  done
  if [[ "$TX_CREATED_DROPIN_DIR" -eq 1 && -d "$DROPIN_DIR" && ! -L "$DROPIN_DIR" ]]; then
    rmdir "$DROPIN_DIR" 2>/dev/null || true
  fi
  if [[ "$TX_TOUCHED_SYSTEMD" -eq 1 && -d /run/systemd/system ]]; then
    systemctl daemon-reload 2>/dev/null || {
      echo "$PROG: ROLLBACK ERROR: systemctl daemon-reload failed during rollback" >&2
      rb_fail=1
    }
  fi
  TX_RECORDS=()
  TX_CREATED_DROPIN_DIR=0
  TX_TOUCHED_SYSTEMD=0
  if [[ "$rb_fail" -ne 0 ]]; then
    if [[ -n "$TX_BACKUP_DIR" && -d "$TX_BACKUP_DIR" ]]; then
      echo "$PROG: ROLLBACK INCOMPLETE: preserved backup directory at $TX_BACKUP_DIR for manual recovery." >&2
    fi
    return 1
  fi
  if [[ -n "$TX_BACKUP_DIR" && -d "$TX_BACKUP_DIR" ]]; then
    rm -rf "$TX_BACKUP_DIR" || true
    TX_BACKUP_DIR=""
  fi
  rmdir "$STAMP_DIR" 2>/dev/null || true
  return 0
}

cleanup_tmp() {
  local f rb_ok=1
  if [[ "$TX_ACTIVE" -eq 1 ]]; then
    TX_ACTIVE=0
    if ! rollback_tx; then
      rb_ok=0
    fi
  fi
  for f in "${TMP_FILES[@]:-}"; do
    [[ -n "$f" ]] && rm -f "$f" 2>/dev/null || true
  done
  TMP_FILES=()
  if [[ "$rb_ok" -eq 1 && -n "$TX_BACKUP_DIR" && -d "$TX_BACKUP_DIR" ]]; then
    rm -rf "$TX_BACKUP_DIR" || true
    TX_BACKUP_DIR=""
  fi
}

on_signal() {
  local sig="$1"
  cleanup_tmp
  trap - EXIT "$sig"
  kill -s "$sig" "$$" 2>/dev/null || exit 130
}

trap cleanup_tmp EXIT
trap 'on_signal HUP' HUP
trap 'on_signal INT' INT
trap 'on_signal TERM' TERM

usage() {
  cat <<'EOF'
Usage: deploy/studio-service.sh <command> [options]

Manage a manual /usr/local ResoMatcha Studio systemd service from a source tree.
On Debian 13, prefer installing the .deb packages via apt instead.

Commands:
  install            Verify /usr/local binaries, create/verify 'resomatcha' account,
                     preserve existing /etc/resomatcha/studio.conf and edited units,
                     and install unit/tmpfiles
  enable-pipedal     Configure optional PiPedal shared library, drop-in, and visudo-verified sudoers
  disable-pipedal    Revoke unmodified manual PiPedal sudoers/drop-in/tmpfiles and return to standalone mode
  uninstall          Stop/disable manual service and remove unmodified manual service/sudoers config
                     (preserves studio.conf, edited configs, profiles, recordings, account, and binaries)
  check [--pipedal]  Non-destructive pre-flight safety check before install, update, or PiPedal setup
  -h, --help         Show this help message and exit
EOF
}

verify_installed_binary() {
  local bin="$1"
  local label="$2"
  check_trusted_path "$bin" f
  [[ -x "$bin" ]] || die "$label is not executable: $bin"
  if is_dpkg_owned "$bin"; then
    die "$label is owned by dpkg ($bin); manage it via apt/dpkg instead."
  fi
}

verify_local_binaries() {
  local d
  for d in /usr /usr/local /usr/local/bin /usr/local/libexec /usr/local/libexec/resomatcha; do
    check_trusted_path "$d" d
  done
  verify_installed_binary "$STUDIO_BIN" "Studio binary"
  verify_installed_binary "$DSP_BIN" "internal DSP binary"
}

verify_audio_ctl() {
  verify_installed_binary "$AUDIO_CTL" "PiPedal audio control helper"
  if ! grep -Fq "exec /usr/bin/sudo -n -- $AUDIO_CTL \"\$1\"" "$AUDIO_CTL"; then
    die "$AUDIO_CTL does not reference fixed sudo target $AUDIO_CTL. Reinstall --component PiPedal configured with -DCMAKE_INSTALL_PREFIX=/usr/local -DCMAKE_INSTALL_LIBEXECDIR=libexec/resomatcha."
  fi
}

ensure_resomatcha_account() {
  check_account_compatibility
  if ! getent passwd resomatcha >/dev/null 2>&1; then
    if command -v adduser >/dev/null 2>&1; then
      if getent group resomatcha >/dev/null 2>&1; then
        adduser --system --no-create-home \
          --home /nonexistent --shell /usr/sbin/nologin \
          --ingroup resomatcha --comment "ResoMatcha Studio" \
          --disabled-login resomatcha >/dev/null
      else
        adduser --system --group --no-create-home \
          --home /nonexistent --shell /usr/sbin/nologin \
          --comment "ResoMatcha Studio" \
          --disabled-login resomatcha >/dev/null
      fi
    elif command -v useradd >/dev/null 2>&1; then
      if getent group resomatcha >/dev/null 2>&1; then
        useradd --system --no-create-home \
          --home-dir /nonexistent --shell /usr/sbin/nologin \
          --gid resomatcha --comment "ResoMatcha Studio" resomatcha
      else
        useradd --system --user-group --no-create-home \
          --home-dir /nonexistent --shell /usr/sbin/nologin \
          --comment "ResoMatcha Studio" resomatcha
      fi
      passwd -l resomatcha >/dev/null
    else
      die "neither adduser nor useradd is available to create system user 'resomatcha'."
    fi
  fi
  check_account_compatibility
}

render_unit_file() {
  local out="$1"
  sed -e "s|^ExecStart=/usr/bin/resomatcha-studio\$|ExecStart=$STUDIO_BIN|" \
      -e '/^Documentation=/d' \
      "$ROOT/debian/resomatcha-studio.service" > "$out"
}

render_manual_sudoers() {
  local out="$1"
  sed -e "s|^# Managed by resomatcha-pipedal.*|$MANUAL_SUDOERS_HEADER|" \
      -e "s|/usr/libexec/resomatcha/resomatcha-audio-ctl|$AUDIO_CTL|g" \
      "$ROOT/debian/pipedal.sudoers" > "$out"
}

ensure_stamp_dir() {
  if [[ -L "$STAMP_DIR" || ( -e "$STAMP_DIR" && ! -d "$STAMP_DIR" ) ]]; then
    die "invalid manual state directory: $STAMP_DIR"
  fi
  install -d -m 0700 -o root -g root "$STAMP_DIR"
  check_trusted_path "$STAMP_DIR" d
}

write_stamp_atomic() {
  local stamp="$1"
  local sha="$2"
  ensure_stamp_dir
  local tmp_s="$STAMP_DIR/.$(basename "$stamp").tmp.$$"
  register_tmp "$tmp_s"
  rm -f "$tmp_s"
  local old_umask
  old_umask=$(umask)
  umask 0177
  printf '%s\n' "$sha" > "$tmp_s"
  chown root:root "$tmp_s"
  chmod 0600 "$tmp_s"
  umask "$old_umask"
  if ! read_exact_sha256_file "$tmp_s" || [[ "$EXACT_SHA256" != "$sha" ]]; then
    die "failed to stage management stamp: $stamp"
  fi
  mv -f "$tmp_s" "$stamp"
}

# Read and validate a SHA-256 stamp file byte-for-byte without unbounded reads:
# requires exact size 64 or 65 bytes, pure ASCII lowercase hex [0-9a-f]{64}, and
# either 0 or 1 trailing LF (no extra tokens, spaces, CR, NUL, or extra lines).
# Sets EXACT_SHA256 on success; returns 1 on any error or mismatch.
read_exact_sha256_file() {
  local file="$1"
  EXACT_SHA256=""
  if ! stat_path_meta "$file"; then
    return 1
  fi
  if [[ "$STAT_SIZE" -ne 64 && "$STAT_SIZE" -ne 65 ]]; then
    return 1
  fi
  if [[ ! -r "$file" ]]; then
    return 1
  fi
  local raw_hex="" rc=0
  raw_hex=$(LC_ALL=C od -An -v -tx1 < "$file" 2>/dev/null) || rc=$?
  if [[ "$rc" -ne 0 ]]; then
    return 1
  fi
  local hex_bytes=""
  hex_bytes=$(printf '%s' "$raw_hex" | tr -d ' \t\r\n')
  if [[ "$STAT_SIZE" -eq 64 ]]; then
    [[ "${#hex_bytes}" -eq 128 && "$hex_bytes" =~ ^(3[0-9]|6[1-6]){64}$ ]] || return 1
  else
    [[ "${#hex_bytes}" -eq 130 && "$hex_bytes" =~ ^(3[0-9]|6[1-6]){64}0a$ ]] || return 1
  fi
  local extracted=""
  extracted=$(LC_ALL=C head -c 64 "$file" 2>/dev/null) || rc=$?
  if [[ "$rc" -ne 0 || "${#extracted}" -ne 64 || ! "$extracted" =~ ^[0-9a-f]{64}$ ]]; then
    return 1
  fi
  EXACT_SHA256="$extracted"
  return 0
}

# Validate a management stamp without trusting symlinks, untrusted permissions,
# stat failures, or malformed hashes. Sets STAMP_STATE (absent | valid | invalid) and STAMP_SHA.
validate_stamp_file() {
  local stamp="$1"
  local label="$2"
  STAMP_STATE="absent"
  STAMP_SHA=""

  if [[ -L "$STAMP_DIR" || ( -e "$STAMP_DIR" && ! -d "$STAMP_DIR" ) ]]; then
    echo "$PROG: invalid manual state directory (not a directory or symlink): $STAMP_DIR" >&2
    STAMP_STATE="invalid"
    return 1
  fi
  if [[ -d "$STAMP_DIR" ]]; then
    if ! stat_path_meta "$STAMP_DIR"; then
      echo "$PROG: failed to stat manual state directory: $STAMP_DIR" >&2
      STAMP_STATE="invalid"
      return 1
    fi
    if [[ "$STAT_UID" -ne 0 || $((STAT_MODE_DEC & 0022)) -ne 0 ]]; then
      echo "$PROG: untrusted permissions on manual state directory: $STAMP_DIR" >&2
      STAMP_STATE="invalid"
      return 1
    fi
  fi

  if [[ ! -e "$stamp" && ! -L "$stamp" ]]; then
    STAMP_STATE="absent"
    return 0
  fi
  if [[ -L "$stamp" || ! -f "$stamp" ]]; then
    echo "$PROG: invalid management stamp for $label (symlink or non-regular): $stamp" >&2
    STAMP_STATE="invalid"
    return 1
  fi
  if ! stat_path_meta "$stamp"; then
    echo "$PROG: failed to stat management stamp for $label: $stamp" >&2
    STAMP_STATE="invalid"
    return 1
  fi
  if [[ "$STAT_UID" -ne 0 || $((STAT_MODE_DEC & 0022)) -ne 0 ]]; then
    echo "$PROG: untrusted management stamp ownership/mode for $label: $stamp" >&2
    STAMP_STATE="invalid"
    return 1
  fi
  if ! read_exact_sha256_file "$stamp"; then
    echo "$PROG: malformed SHA-256 management stamp for $label: $stamp" >&2
    STAMP_STATE="invalid"
    return 1
  fi
  STAMP_STATE="valid"
  STAMP_SHA="$EXACT_SHA256"
  return 0
}

# Inspect a managed config file before mutating anything.
# Sets MF_ACTION to: create | update | preserve
inspect_managed_file() {
  local dest="$1"
  local stamp="$2"
  local tpl_sha="$3"
  local label="$4"
  local validate_visudo="${5:-0}"
  MF_ACTION=""

  if ! validate_stamp_file "$stamp" "$label"; then
    die "refusing to proceed with invalid or untrusted management stamp for $label: $stamp"
  fi
  local rec_sha="$STAMP_SHA"

  if [[ ! -e "$dest" && ! -L "$dest" ]]; then
    MF_ACTION="create"
    return 0
  fi

  check_trusted_path "$dest" f
  local cur_sha
  cur_sha=$(sha256sum "$dest" | awk '{print $1}')
  if [[ -n "$rec_sha" && "$cur_sha" != "$rec_sha" ]]; then
    if [[ "$validate_visudo" -eq 1 ]]; then
      if ! visudo -cf "$dest" >/dev/null 2>&1; then
        die "locally modified $dest failed visudo validation; fix it first."
      fi
    fi
    MF_ACTION="preserve"
    return 0
  fi
  if [[ -z "$rec_sha" && "$cur_sha" != "$tpl_sha" ]]; then
    die "refusing to overwrite pre-existing unmanaged $label: $dest"
  fi
  MF_ACTION="update"
}

# Install or update a managed file atomically inside an optional transaction.
# Records rollback metadata into TX_RECORDS when TX_ACTIVE=1.
apply_managed_file() {
  local action="$1"
  local src_file="$2"
  local dest="$3"
  local stamp="$4"
  local mode="$5"
  local tpl_sha="$6"
  local label="$7"
  local is_sudoers="${8:-0}"

  if [[ "$action" == "preserve" ]]; then
    echo "Preserving locally modified $dest" >&2
    return 0
  fi

  local backup_file="" backup_stamp=""
  if [[ "$TX_ACTIVE" -eq 1 && "$action" == "update" ]]; then
    backup_file="$TX_BACKUP_DIR/$(basename "$dest").prev"
    local old_umask
    old_umask=$(umask)
    umask 0377
    cp "$dest" "$backup_file"
    chown root:root "$backup_file"
    chmod "$mode" "$backup_file"
    umask "$old_umask"
    if [[ -f "$stamp" ]]; then
      backup_stamp="$TX_BACKUP_DIR/$(basename "$stamp").prev"
      old_umask=$(umask)
      umask 0177
      cp "$stamp" "$backup_stamp"
      chown root:root "$backup_stamp"
      chmod 0600 "$backup_stamp"
      umask "$old_umask"
    fi
  fi

  local dest_dir tmp_dest
  dest_dir=$(dirname "$dest")
  tmp_dest="$dest_dir/.$(basename "$dest").tmp.$$"
  register_tmp "$tmp_dest"
  rm -f "$tmp_dest"
  local old_umask
  old_umask=$(umask)
  if [[ "$is_sudoers" -eq 1 ]]; then
    umask 0377
  else
    umask 0022
  fi
  cp "$src_file" "$tmp_dest"
  chown root:root "$tmp_dest"
  chmod "$mode" "$tmp_dest"
  umask "$old_umask"

  if [[ "$is_sudoers" -eq 1 ]]; then
    if ! visudo -cf "$tmp_dest" >/dev/null 2>&1; then
      die "visudo validation failed for rendered $label."
    fi
  fi

  # Register rollback record BEFORE replacing destination so even an interrupt during mv/visudo/stamp reverts cleanly.
  if [[ "$TX_ACTIVE" -eq 1 ]]; then
    TX_RECORDS+=("${action}|${dest}|${stamp}|${mode}|${backup_file}|${backup_stamp}")
  fi

  mv -f "$tmp_dest" "$dest"

  if [[ "$is_sudoers" -eq 1 ]]; then
    if ! visudo -c >/dev/null 2>&1; then
      die "visudo -c failed after installing $dest; rolling back."
    fi
  fi

  write_stamp_atomic "$stamp" "$tpl_sha"
}

# Remove a managed file only if unmodified (matches valid stamp or current template).
# Preserves administrator-edited files WITH their existing valid stamp (so subsequent
# reinstall/re-enable still recognizes them as locally modified instead of unmanaged),
# preserves pre-existing unmanaged files without creating a stamp, and never trusts
# invalid or symlink stamps.
remove_managed_file() {
  local dest="$1"
  local stamp="$2"
  local tpl_sha="$3"
  local label="$4"
  local is_sudoers="${5:-0}"

  local stamp_state="" rec_sha=""
  validate_stamp_file "$stamp" "$label" || true
  stamp_state="$STAMP_STATE"
  rec_sha="$STAMP_SHA"

  if [[ ! -e "$dest" && ! -L "$dest" ]]; then
    if [[ "$stamp_state" == "valid" ]]; then
      rm -f "$stamp"
    elif [[ "$stamp_state" == "invalid" ]]; then
      INVALID_STAMP_FOUND=1
    fi
    return 0
  fi
  if [[ -L "$dest" || ! -f "$dest" ]]; then
    echo "$PROG: preserving non-regular $label path $dest for administrator review." >&2
    PRESERVED_FILES+=("$dest")
    if [[ "$stamp_state" == "invalid" ]]; then
      INVALID_STAMP_FOUND=1
    fi
    return 0
  fi
  local cur_sha=""
  if ! stat_path_meta "$dest"; then
    echo "$PROG: failed to stat $label $dest; preserving it for administrator review." >&2
    PRESERVED_FILES+=("$dest")
    STAT_CHECK_FAILED=1
    if [[ "$stamp_state" == "invalid" ]]; then
      INVALID_STAMP_FOUND=1
    fi
    return 0
  fi
  if [[ "$STAT_UID" -ne 0 ]]; then
    echo "$PROG: preserving non-root-owned $label $dest for administrator review." >&2
    PRESERVED_FILES+=("$dest")
    if [[ "$stamp_state" == "invalid" ]]; then
      INVALID_STAMP_FOUND=1
    fi
    return 0
  fi
  if [[ "$stamp_state" == "invalid" ]]; then
    echo "$PROG: preserving $dest because its management stamp $stamp is invalid or untrusted." >&2
    PRESERVED_FILES+=("$dest")
    INVALID_STAMP_FOUND=1
    return 0
  fi

  cur_sha=$(sha256sum "$dest" | awk '{print $1}')
  if [[ ( "$stamp_state" == "valid" && "$cur_sha" == "$rec_sha" ) || ( "$stamp_state" == "absent" && "$cur_sha" == "$tpl_sha" ) ]]; then
    rm -f "$dest"
    if [[ "$stamp_state" == "valid" ]]; then
      rm -f "$stamp"
    fi
    if [[ "$is_sudoers" -eq 1 ]] && command -v visudo >/dev/null 2>&1; then
      local verr=""
      if ! verr=$(visudo -c 2>&1); then
        echo "$PROG: visudo -c reported an error after removing $dest:" >&2
        echo "$verr" >&2
        VISUDO_FAILED=1
      fi
    fi
  elif [[ "$stamp_state" == "valid" ]]; then
    echo "$PROG: preserving administrator-edited $dest (keeping existing stamp $stamp)." >&2
    PRESERVED_FILES+=("$dest")
  else
    echo "$PROG: preserving pre-existing unmanaged $dest for administrator review." >&2
    PRESERVED_FILES+=("$dest")
  fi
}

check_pipedal_prereqs() {
  local pipedal_gid uploads ugid umode cmd
  pipedal_gid=$(getent group pipedal_d 2>/dev/null | cut -d: -f3 || true)
  [[ -n "$pipedal_gid" ]] || die "PiPedal group 'pipedal_d' not found. Install PiPedal first."
  getent group audio >/dev/null 2>&1 || die "required system group 'audio' not found."
  for cmd in sudo arecord visudo perl; do
    command -v "$cmd" >/dev/null 2>&1 || die "required tool '$cmd' not found."
  done
  uploads="/var/pipedal/audio_uploads"
  local uploads_real=""
  uploads_real=$(readlink -f -- "$uploads" 2>/dev/null || true)
  if [[ -L "$uploads" || ! -d "$uploads" || "$uploads_real" != "$uploads" ]]; then
    die "PiPedal upload directory '$uploads' not found or invalid."
  fi
  if ! stat_path_meta "$uploads"; then
    die "failed to stat PiPedal upload directory '$uploads'."
  fi
  if [[ "$STAT_GID" != "$pipedal_gid" || $((STAT_MODE_DEC & 0010)) -eq 0 || $((STAT_MODE_DEC & 0002)) -ne 0 ]]; then
    die "'$uploads' must belong to group 'pipedal_d', be group-searchable, and not world-writable."
  fi
}

check_all_sudoers_conflicts() {
  check_trusted_path /etc/sudoers.d d
  scan_sudoers_conflicts /etc/sudoers
  local entry base
  for entry in /etc/sudoers.d/*; do
    [[ -e "$entry" ]] || continue
    base=$(basename "$entry")
    case "$base" in
      resomatcha-studio|*.*|*~) continue ;;
    esac
    [[ ! -L "$entry" && -f "$entry" ]] || continue
    scan_sudoers_conflicts "$entry"
  done
}

cmd_check() {
  local check_pipedal=0
  if [[ "${1:-}" == "--pipedal" ]]; then
    check_pipedal=1
    shift
  fi
  [[ $# -eq 0 ]] || die "unexpected argument to check: $1"
  require_root
  check_no_deb_packages resomatcha-studio resomatcha-pipedal
  check_no_pending_recovery
  check_account_compatibility
  if [[ -e "$CONF_FILE" || -L "$CONF_FILE" ]]; then
    [[ ! -L "$CONF_FILE" && -f "$CONF_FILE" ]] || die "invalid config file: $CONF_FILE"
  fi
  verify_local_binaries
  if [[ "$check_pipedal" -eq 1 ]]; then
    check_pipedal_prereqs
    verify_audio_ctl
    check_all_sudoers_conflicts
  fi
  local state_file=""
  state_file=$(get_studio_state_file) || die "cannot determine Studio state file from $CONF_FILE."
  echo "OK: pre-flight checks passed (state file: $state_file)."
}

cmd_install() {
  [[ $# -eq 0 ]] || die "unexpected argument to install: $1"
  require_root
  check_no_deb_packages resomatcha-studio resomatcha-pipedal
  check_no_pending_recovery
  verify_local_binaries

  if [[ -L "$CONF_DIR" ]]; then
    die "refusing symlink config directory: $CONF_DIR"
  fi
  if [[ -L "$CONF_FILE" ]]; then
    die "refusing symlink config file: $CONF_FILE"
  elif [[ -e "$CONF_FILE" && ! -f "$CONF_FILE" ]]; then
    die "config path exists and is not a regular file: $CONF_FILE"
  fi

  check_trusted_path /etc/systemd/system d
  if [[ -e /etc/tmpfiles.d || -L /etc/tmpfiles.d ]]; then
    check_trusted_path /etc/tmpfiles.d d
  fi

  local tmp_unit unit_sha tmpfiles_sha unit_action tmpfiles_action
  tmp_unit=$(mktemp)
  register_tmp "$tmp_unit"
  render_unit_file "$tmp_unit"
  unit_sha=$(sha256sum "$tmp_unit" | awk '{print $1}')
  tmpfiles_sha=$(sha256sum "$ROOT/debian/resomatcha-studio.tmpfiles" | awk '{print $1}')

  inspect_managed_file "$UNIT_FILE" "$STAMP_UNIT" "$unit_sha" "systemd unit" 0
  unit_action="$MF_ACTION"
  inspect_managed_file "$TMPFILES_STUDIO" "$STAMP_TMPFILES_STUDIO" "$tmpfiles_sha" "Studio tmpfiles config" 0
  tmpfiles_action="$MF_ACTION"

  ensure_resomatcha_account

  install -d -m 0755 -o root -g root "$CONF_DIR"
  check_trusted_path "$CONF_DIR" d
  if [[ ! -e "$CONF_FILE" ]]; then
    install -m 0644 -o root -g root "$ROOT/deploy/studio.conf" "$CONF_FILE"
  else
    echo "Preserving existing $CONF_FILE"
  fi

  ensure_stamp_dir
  TX_BACKUP_DIR=$(mktemp -d "$STAMP_DIR/.tx.XXXXXX")
  chmod 0700 "$TX_BACKUP_DIR"
  TX_ACTIVE=1

  apply_managed_file "$unit_action" "$tmp_unit" "$UNIT_FILE" "$STAMP_UNIT" 0644 "$unit_sha" "systemd unit" 0
  TX_TOUCHED_SYSTEMD=1

  install -d -m 0755 -o root -g root /etc/tmpfiles.d
  check_trusted_path /etc/tmpfiles.d d
  apply_managed_file "$tmpfiles_action" "$ROOT/debian/resomatcha-studio.tmpfiles" "$TMPFILES_STUDIO" "$STAMP_TMPFILES_STUDIO" 0644 "$tmpfiles_sha" "Studio tmpfiles config" 0
  if command -v systemd-tmpfiles >/dev/null 2>&1; then
    systemd-tmpfiles --create "$TMPFILES_STUDIO"
  else
    install -d -m 0700 -o resomatcha -g resomatcha /var/lib/resomatcha-studio
    install -d -m 0750 -o resomatcha -g resomatcha /var/lib/resomatcha-studio/profiles
  fi

  if [[ -d /run/systemd/system ]]; then
    systemctl daemon-reload
  fi

  TX_ACTIVE=0
  cleanup_tmp
  echo "Installed manual Studio service unit at $UNIT_FILE."
  echo "Next: sudo systemctl enable --now resomatcha-studio"
}

cmd_enable_pipedal() {
  [[ $# -eq 0 ]] || die "unexpected argument to enable-pipedal: $1"
  require_root
  check_no_deb_packages resomatcha-studio resomatcha-pipedal
  check_no_pending_recovery
  [[ -f "$UNIT_FILE" && ! -L "$UNIT_FILE" ]] || die "$UNIT_FILE not found. Run 'sudo bash deploy/studio-service.sh install' first."
  check_account_compatibility
  getent passwd resomatcha >/dev/null 2>&1 || die "system user 'resomatcha' not found. Run 'install' first."
  check_pipedal_prereqs
  verify_audio_ctl

  # Pre-flight ALL conflicts, paths, and managed-file states BEFORE mutating anything.
  check_trusted_path /etc/systemd/system d
  if [[ -e "$DROPIN_DIR" || -L "$DROPIN_DIR" ]]; then
    check_trusted_path "$DROPIN_DIR" d
  fi
  if [[ -e /etc/tmpfiles.d || -L /etc/tmpfiles.d ]]; then
    check_trusted_path /etc/tmpfiles.d d
  fi
  check_all_sudoers_conflicts

  local tmp_sudoers_render tmpfiles_sha dropin_sha sudoers_sha
  local tmpfiles_action dropin_action sudoers_action
  tmp_sudoers_render=$(mktemp)
  register_tmp "$tmp_sudoers_render"
  render_manual_sudoers "$tmp_sudoers_render"
  tmpfiles_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.tmpfiles" | awk '{print $1}')
  dropin_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.10-pipedal.conf" | awk '{print $1}')
  sudoers_sha=$(sha256sum "$tmp_sudoers_render" | awk '{print $1}')

  inspect_managed_file "$TMPFILES_PIPEDAL" "$STAMP_TMPFILES_PIPEDAL" "$tmpfiles_sha" "PiPedal tmpfiles config" 0
  tmpfiles_action="$MF_ACTION"
  inspect_managed_file "$DROPIN_FILE" "$STAMP_DROPIN" "$dropin_sha" "PiPedal systemd drop-in" 0
  dropin_action="$MF_ACTION"
  inspect_managed_file "$SUDOERS_DEST" "$STAMP_SUDOERS" "$sudoers_sha" "PiPedal sudoers rule" 1
  sudoers_action="$MF_ACTION"

  # Prepare shared directories safely (FD-pinned fchown/fchmod) BEFORE mutating system config.
  ensure_pipedal_shared_dirs

  ensure_stamp_dir
  TX_BACKUP_DIR=$(mktemp -d "$STAMP_DIR/.tx.XXXXXX")
  chmod 0700 "$TX_BACKUP_DIR"
  TX_ACTIVE=1

  install -d -m 0755 -o root -g root /etc/tmpfiles.d
  check_trusted_path /etc/tmpfiles.d d
  apply_managed_file "$tmpfiles_action" "$ROOT/debian/resomatcha-pipedal.tmpfiles" "$TMPFILES_PIPEDAL" "$STAMP_TMPFILES_PIPEDAL" 0644 "$tmpfiles_sha" "PiPedal tmpfiles config" 0
  if command -v systemd-tmpfiles >/dev/null 2>&1; then
    systemd-tmpfiles --create "$TMPFILES_PIPEDAL"
  fi

  if [[ ! -d "$DROPIN_DIR" ]]; then
    install -d -m 0755 -o root -g root "$DROPIN_DIR"
    TX_CREATED_DROPIN_DIR=1
  fi
  check_trusted_path "$DROPIN_DIR" d
  apply_managed_file "$dropin_action" "$ROOT/debian/resomatcha-pipedal.10-pipedal.conf" "$DROPIN_FILE" "$STAMP_DROPIN" 0644 "$dropin_sha" "PiPedal systemd drop-in" 0
  TX_TOUCHED_SYSTEMD=1

  apply_managed_file "$sudoers_action" "$tmp_sudoers_render" "$SUDOERS_DEST" "$STAMP_SUDOERS" 0440 "$sudoers_sha" "PiPedal sudoers rule" 1

  if [[ -d /run/systemd/system ]]; then
    systemctl daemon-reload
  fi

  TX_ACTIVE=0
  cleanup_tmp
  echo "Enabled manual PiPedal integration (drop-in, shared directory, and sudoers)."
  echo "Next: sudo systemctl restart resomatcha-studio"
}

cmd_disable_pipedal() {
  [[ $# -eq 0 ]] || die "unexpected argument to disable-pipedal: $1"
  require_root
  check_no_deb_packages resomatcha-pipedal
  check_no_pending_recovery

  local tmp_sudoers_render tmpfiles_sha dropin_sha sudoers_sha
  tmp_sudoers_render=$(mktemp)
  register_tmp "$tmp_sudoers_render"
  render_manual_sudoers "$tmp_sudoers_render"
  tmpfiles_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.tmpfiles" | awk '{print $1}')
  dropin_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.10-pipedal.conf" | awk '{print $1}')
  sudoers_sha=$(sha256sum "$tmp_sudoers_render" | awk '{print $1}')

  VISUDO_FAILED=0
  INVALID_STAMP_FOUND=0
  STAT_CHECK_FAILED=0
  PRESERVED_FILES=()
  remove_managed_file "$SUDOERS_DEST" "$STAMP_SUDOERS" "$sudoers_sha" "PiPedal sudoers rule" 1
  remove_managed_file "$DROPIN_FILE" "$STAMP_DROPIN" "$dropin_sha" "PiPedal systemd drop-in" 0
  rmdir "$DROPIN_DIR" 2>/dev/null || true
  remove_managed_file "$TMPFILES_PIPEDAL" "$STAMP_TMPFILES_PIPEDAL" "$tmpfiles_sha" "PiPedal tmpfiles config" 0
  rmdir "$STAMP_DIR" 2>/dev/null || true

  if [[ -d /run/systemd/system ]]; then
    systemctl daemon-reload
    local st_rc=0
    systemd_unit_active_state resomatcha-studio.service || st_rc=$?
    if [[ "$st_rc" -eq 0 ]]; then
      systemctl restart resomatcha-studio.service
    elif [[ "$st_rc" -ne 1 ]]; then
      die "failed to query resomatcha-studio.service state after disabling PiPedal integration."
    fi
  fi

  if [[ "$VISUDO_FAILED" -ne 0 ]]; then
    die "disabled managed PiPedal integration, but 'visudo -c' failed on remaining sudoers configuration. Fix sudoers before continuing."
  fi
  if [[ "$INVALID_STAMP_FOUND" -ne 0 ]]; then
    die "encountered invalid or untrusted management stamp(s); affected file(s) were preserved for administrator review: ${PRESERVED_FILES[*]:-none}"
  fi
  if [[ "$STAT_CHECK_FAILED" -ne 0 ]]; then
    die "failed to verify ownership/metadata of managed file(s); affected file(s) were preserved for administrator review: ${PRESERVED_FILES[*]:-none}"
  fi
  if [[ "${#PRESERVED_FILES[@]}" -gt 0 ]]; then
    echo "Partial disable: preserved administrator-edited or unmanaged file(s): ${PRESERVED_FILES[*]}."
    echo "PiPedal permissions or systemd overrides may still remain active until reviewed."
  else
    echo "Disabled manual PiPedal integration (profiles, studio.conf, and PiPedal settings preserved)."
  fi
}

cmd_uninstall() {
  [[ $# -eq 0 ]] || die "unexpected argument to uninstall: $1"
  require_root
  check_no_deb_packages resomatcha-studio resomatcha-pipedal
  check_no_pending_recovery

  if [[ -d /run/systemd/system ]]; then
    local st_rc=0
    systemd_unit_active_state resomatcha-studio.service || st_rc=$?
    if [[ "$st_rc" -eq 0 ]]; then
      systemctl stop resomatcha-studio.service
    elif [[ "$st_rc" -ne 1 ]]; then
      die "failed to query resomatcha-studio.service state before uninstall."
    fi
    if systemctl is-enabled --quiet resomatcha-studio.service 2>/dev/null; then
      systemctl disable resomatcha-studio.service
    fi
  fi

  local tmp_unit tmp_sudoers_render unit_sha tmpfiles_s_sha tmpfiles_p_sha dropin_sha sudoers_sha
  tmp_unit=$(mktemp)
  register_tmp "$tmp_unit"
  render_unit_file "$tmp_unit"
  tmp_sudoers_render=$(mktemp)
  register_tmp "$tmp_sudoers_render"
  render_manual_sudoers "$tmp_sudoers_render"

  unit_sha=$(sha256sum "$tmp_unit" | awk '{print $1}')
  tmpfiles_s_sha=$(sha256sum "$ROOT/debian/resomatcha-studio.tmpfiles" | awk '{print $1}')
  tmpfiles_p_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.tmpfiles" | awk '{print $1}')
  dropin_sha=$(sha256sum "$ROOT/debian/resomatcha-pipedal.10-pipedal.conf" | awk '{print $1}')
  sudoers_sha=$(sha256sum "$tmp_sudoers_render" | awk '{print $1}')

  VISUDO_FAILED=0
  INVALID_STAMP_FOUND=0
  STAT_CHECK_FAILED=0
  PRESERVED_FILES=()
  remove_managed_file "$SUDOERS_DEST" "$STAMP_SUDOERS" "$sudoers_sha" "PiPedal sudoers rule" 1
  remove_managed_file "$DROPIN_FILE" "$STAMP_DROPIN" "$dropin_sha" "PiPedal systemd drop-in" 0
  rmdir "$DROPIN_DIR" 2>/dev/null || true
  remove_managed_file "$UNIT_FILE" "$STAMP_UNIT" "$unit_sha" "systemd unit" 0
  remove_managed_file "$TMPFILES_PIPEDAL" "$STAMP_TMPFILES_PIPEDAL" "$tmpfiles_p_sha" "PiPedal tmpfiles config" 0
  remove_managed_file "$TMPFILES_STUDIO" "$STAMP_TMPFILES_STUDIO" "$tmpfiles_s_sha" "Studio tmpfiles config" 0
  rmdir "$STAMP_DIR" 2>/dev/null || true

  if [[ -d /run/systemd/system ]]; then
    systemctl daemon-reload
  fi

  if [[ "$VISUDO_FAILED" -ne 0 ]]; then
    die "removed managed Studio service configuration, but 'visudo -c' failed on remaining sudoers configuration. Fix sudoers before continuing."
  fi
  if [[ "$INVALID_STAMP_FOUND" -ne 0 ]]; then
    die "encountered invalid or untrusted management stamp(s); affected file(s) were preserved for administrator review: ${PRESERVED_FILES[*]:-none}"
  fi
  if [[ "$STAT_CHECK_FAILED" -ne 0 ]]; then
    die "failed to verify ownership/metadata of managed file(s); affected file(s) were preserved for administrator review: ${PRESERVED_FILES[*]:-none}"
  fi
  if [[ "${#PRESERVED_FILES[@]}" -gt 0 ]]; then
    echo "Partial uninstall: preserved administrator-edited or unmanaged file(s): ${PRESERVED_FILES[*]}."
    echo "Manual service configuration or permissions may still remain active until reviewed."
  else
    echo "Removed manual Studio service configuration."
  fi
  echo "Preserved: $CONF_FILE, /var/lib/resomatcha-studio, profiles, 'resomatcha' account, and /usr/local binaries."
}

case "${1:-}" in
  install)         shift; cmd_install "$@" ;;
  enable-pipedal)  shift; cmd_enable_pipedal "$@" ;;
  disable-pipedal) shift; cmd_disable_pipedal "$@" ;;
  uninstall)       shift; cmd_uninstall "$@" ;;
  check)           shift; cmd_check "$@" ;;
  -h|--help|"")    usage; exit 0 ;;
  *)               echo "Unknown command: $1" >&2; usage >&2; exit 2 ;;
esac
