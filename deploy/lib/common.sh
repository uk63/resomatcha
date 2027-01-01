# Shared safety helpers for source-tree deployment scripts (deploy/studio-service.sh,
# deploy/uninstall.sh). Not installed into /usr or Debian packages.

# shellcheck source=deploy/lib/studio-conf.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/studio-conf.sh"

die() {
  echo "${PROG:-resomatcha}: $*" >&2
  exit 1
}

require_root() {
  if [[ "$(id -u)" -ne 0 ]]; then
    die "this command must be run as root (for example with sudo)."
  fi
}

# Check whether any of the named Debian packages is installed (or half-installed).
# Distinguishes "package not found" from unexpected dpkg-query database failures.
check_no_deb_packages() {
  command -v dpkg-query >/dev/null 2>&1 || return 0
  local pkg st err_file
  for pkg in "$@"; do
    err_file=$(mktemp)
    st=""
    if st=$(LC_ALL=C dpkg-query -W -f='${Status}\n' "$pkg" 2>"$err_file"); then
      rm -f "$err_file"
      case "$st" in
        *"not-installed"|*"config-files") ;;
        *)
          die "Debian package '$pkg' is installed ($st). Manage it with apt/dpkg instead of mixing manual /usr/local files."
          ;;
      esac
    else
      if ! grep -Fq "no packages found matching $pkg" "$err_file"; then
        cat "$err_file" >&2
        rm -f "$err_file"
        die "dpkg-query failed unexpectedly while checking '$pkg'."
      fi
      rm -f "$err_file"
    fi
  done
}

# Returns 0 if path is owned by a dpkg package, 1 if unowned, and exits on unexpected dpkg errors.
is_dpkg_owned() {
  local target="$1"
  command -v dpkg >/dev/null 2>&1 || return 1
  local err_file
  err_file=$(mktemp)
  if LC_ALL=C dpkg -S "$target" >/dev/null 2>"$err_file"; then
    rm -f "$err_file"
    return 0
  fi
  if grep -Fq "no path found matching pattern" "$err_file"; then
    rm -f "$err_file"
    return 1
  fi
  cat "$err_file" >&2
  rm -f "$err_file"
  die "dpkg -S failed unexpectedly while checking ownership of $target."
}

get_studio_state_file() {
  resolve_studio_state_file "${PROG:-studio-service}"
}

# Verify that the deepest existing ancestor of a path is searchable so EACCES
# is never mistaken for ENOENT when checking paused.json.
check_state_path_inspectable() {
  local target="$1"
  local cur="$target"
  local parent=""
  while [[ "$cur" != "/" ]]; do
    parent=$(dirname "$cur")
    if [[ -L "$parent" ]]; then
      if [[ -d "$parent" && ! -x "$parent" ]]; then
        echo "cannot inspect recovery state at $target (permission denied on $parent; run with sudo)"
        return 1
      fi
      return 0
    fi
    if [[ -e "$parent" ]]; then
      if [[ ! -d "$parent" ]]; then
        echo "invalid recovery state path $target (parent $parent is not a directory)"
        return 1
      fi
      if [[ ! -x "$parent" ]]; then
        echo "cannot inspect recovery state at $target (permission denied on $parent; run with sudo)"
        return 1
      fi
      return 0
    fi
    cur="$parent"
  done
  return 0
}

# Non-fatal inspection helper returning 0 when no pending recovery exists, or
# printing the reason to stdout and returning 1 when blocked or uninspectable.
inspect_pending_recovery() {
  local state_file="" rc=0
  state_file=$(get_studio_state_file) || rc=$?
  if [[ "$rc" -ne 0 || -z "$state_file" ]]; then
    echo "cannot parse RESOMATCHA_STATE_FILE from /etc/resomatcha/studio.conf"
    return 1
  fi
  local perm_msg=""
  if ! perm_msg=$(check_state_path_inspectable "$state_file"); then
    echo "$perm_msg"
    return 1
  fi
  if [[ -e "$state_file" || -L "$state_file" ]]; then
    echo "unresolved audio recovery marker present at $state_file. Finish recording and confirm PiPedal has resumed first."
    return 1
  fi
  return 0
}

check_no_pending_recovery() {
  local reason=""
  if ! reason=$(inspect_pending_recovery); then
    die "$reason"
  fi
}

# Check systemd unit active state without silently treating systemctl errors as inactive.
# Returns: 0 = active/transitioning, 1 = confirmed inactive/not-loaded, 2 = unexpected error
# (prints error detail to stderr on return 2).
systemd_unit_active_state() {
  local unit="$1"
  if [[ ! -d /run/systemd/system ]]; then
    return 1
  fi
  if ! command -v systemctl >/dev/null 2>&1; then
    echo "systemd is running but systemctl was not found while checking $unit." >&2
    return 2
  fi
  local out="" err_file="" rc=0
  err_file=$(mktemp)
  out=$(LC_ALL=C systemctl is-active "$unit" 2>"$err_file") || rc=$?
  local err_txt=""
  err_txt=$(cat "$err_file" 2>/dev/null || true)
  rm -f "$err_file"
  case "$out" in
    active|activating|reloading|deactivating)
      return 0 ;;
    inactive|failed|unknown)
      return 1 ;;
    *)
      if [[ -n "$err_txt" ]]; then
        echo "systemctl is-active $unit failed (exit $rc): $err_txt" >&2
      else
        echo "systemctl is-active $unit returned unexpected state '${out:-<empty>}' (exit $rc)." >&2
      fi
      return 2 ;;
  esac
}

# Safely query UID, GID, octal mode, and byte size without ever treating stat
# failure or empty/malformed output as numeric 0.
# Sets STAT_UID, STAT_GID, STAT_MODE_OCT, STAT_MODE_DEC, STAT_SIZE; returns 1 on failure.
stat_path_meta() {
  local target="$1"
  STAT_UID=""
  STAT_GID=""
  STAT_MODE_OCT=""
  STAT_MODE_DEC=""
  STAT_SIZE=""
  local raw="" rc=0
  raw=$(LC_ALL=C stat -c '%u %g %a %s' -- "$target" 2>/dev/null) || rc=$?
  if [[ "$rc" -ne 0 || -z "$raw" ]]; then
    return 1
  fi
  local u="" g="" m="" s="" extra=""
  read -r u g m s extra <<< "$raw" || return 1
  if [[ -n "$extra" ]]; then
    return 1
  fi
  if [[ ! "$u" =~ ^[0-9]+$ || ! "$g" =~ ^[0-9]+$ || ! "$m" =~ ^[0-7]{3,4}$ || ! "$s" =~ ^[0-9]+$ ]]; then
    return 1
  fi
  STAT_UID="$u"
  STAT_GID="$g"
  STAT_MODE_OCT="$m"
  STAT_MODE_DEC=$((8#$m))
  STAT_SIZE="$s"
  return 0
}

check_trusted_path() {
  local p="$1"
  local kind="$2"
  [[ ! -L "$p" ]] || die "refusing symlink: $p"
  if [[ "$kind" == "d" ]]; then
    [[ -d "$p" ]] || die "expected directory: $p"
  elif [[ "$kind" == "f" ]]; then
    [[ -f "$p" ]] || die "expected regular file: $p"
  fi
  local real_p=""
  real_p=$(readlink -f -- "$p") || die "cannot resolve path: $p"
  [[ "$real_p" == "$p" ]] || die "path contains symlink component: $p"
  if ! stat_path_meta "$p"; then
    die "failed to stat path metadata: $p"
  fi
  if [[ "$STAT_UID" -ne 0 || $((STAT_MODE_DEC & 0022)) -ne 0 ]]; then
    die "path must be root-owned and not group/world-writable: $p"
  fi
}

sys_id_max() {
  local max_key="$1"
  local min_key="$2"
  if [[ -r /etc/login.defs ]]; then
    local val
    val=$(awk -v mk="$max_key" -v nk="$min_key" '
      $1 == mk && $2 ~ /^[0-9]+$/ { sm = $2; has_sm = 1 }
      $1 == nk && $2 ~ /^[0-9]+$/ { mn = $2; has_mn = 1 }
      END {
        if (has_sm) print sm;
        else if (has_mn && mn > 0) print mn - 1;
        else print 999;
      }
    ' /etc/login.defs)
    printf '%s\n' "${val:-999}"
  else
    printf '999\n'
  fi
}

check_account_compatibility() {
  local pw_line grp_line max_uid max_gid
  pw_line=$(getent passwd resomatcha 2>/dev/null || true)
  grp_line=$(getent group resomatcha 2>/dev/null || true)
  max_uid=$(sys_id_max SYS_UID_MAX UID_MIN)
  max_gid=$(sys_id_max SYS_GID_MAX GID_MIN)

  if [[ -n "$pw_line" ]]; then
    local _name _pw uid gid gecos home shell grp_gid rev_name local_dup gecos_main shell_ok pw_status groups_ok gids g
    IFS=: read -r _name _pw uid gid gecos home shell <<< "$pw_line"
    grp_gid=""
    if [[ -n "$grp_line" ]]; then
      grp_gid=$(printf '%s\n' "$grp_line" | cut -d: -f3)
    fi
    rev_name=$(getent passwd "$uid" 2>/dev/null | cut -d: -f1 || true)
    local_dup=0
    if [[ -r /etc/passwd ]]; then
      local_dup=$(awk -F: -v u="$uid" '$3 == u { c++ } END { print c+0 }' /etc/passwd)
    fi
    gecos_main="${gecos%%,*}"
    shell_ok=0
    case "$shell" in
      /usr/sbin/nologin|/sbin/nologin|/bin/false) shell_ok=1 ;;
    esac
    pw_status=$(passwd -S resomatcha 2>/dev/null | awk '{print $2}' || true)
    groups_ok=1
    gids=$(id -G resomatcha 2>/dev/null || true)
    if [[ -z "$gids" || -z "$grp_gid" ]]; then
      groups_ok=0
    else
      for g in $gids; do
        if [[ "$g" != "$grp_gid" ]]; then
          groups_ok=0
        fi
      done
    fi
    if [[ -z "$uid" || "$uid" -eq 0 || "$uid" -gt "$max_uid" \
      || "$rev_name" != "resomatcha" || "$local_dup" -gt 1 \
      || "$shell_ok" -ne 1 || "$home" != "/nonexistent" \
      || "$gecos_main" != "ResoMatcha Studio" \
      || "$gid" != "$grp_gid" || "$groups_ok" -ne 1 \
      || "$pw_status" != "L" ]]; then
      die "incompatible existing 'resomatcha' account detected; refusing to modify unrelated account."
    fi
  elif [[ -n "$grp_line" ]]; then
    local gid local_gdup
    gid=$(printf '%s\n' "$grp_line" | cut -d: -f3)
    local_gdup=0
    if [[ -r /etc/group ]]; then
      local_gdup=$(awk -F: -v g="$gid" '$3 == g { c++ } END { print c+0 }' /etc/group)
    fi
    if [[ -z "$gid" || "$gid" -eq 0 || "$gid" -gt "$max_gid" || "$local_gdup" -gt 1 ]]; then
      die "incompatible existing 'resomatcha' group detected; refusing to modify unrelated group."
    fi
  fi
}

scan_sudoers_conflicts() {
  local file="$1"
  [[ -f "$file" ]] || return 0
  if awk '
    /^[[:space:]]*($|#)/ { next }
    /resomatcha-audio-ctl/ || /^[[:space:]]*(Defaults:resomatcha([[:space:]]|$)|resomatcha[[:space:]])/ { found = 1; exit }
    END { exit !found }
  ' "$file"; then
    die "conflicting or duplicate sudoers rule found in $file; remove duplicate permission first."
  fi
}

# Pin every path component with O_RDONLY|O_DIRECTORY|O_NOFOLLOW + chdir(fd) and mutate
# ownership/mode solely via fchown(fd)/fchmod(fd) (non-recursive).
ensure_pipedal_shared_dirs() {
  perl -e '
    use strict;
    use warnings;
    use Errno qw(ENOENT EEXIST);
    use Fcntl qw(O_RDONLY O_DIRECTORY O_NOFOLLOW S_ISDIR);

    my $pipedal_gid = getgrnam("pipedal_d");
    die "studio-service: PiPedal group pipedal_d not found\n" unless defined $pipedal_gid;
    my $reso_uid = getpwnam("resomatcha");

    sub open_dir_nofollow {
      my ($name, $label) = @_;
      sysopen(my $fh, $name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
        or die "studio-service: refusing unsafe or missing directory $label: $!\n";
      my @st = stat($fh) or die "studio-service: fstat failed on $label: $!\n";
      die "studio-service: not a directory: $label\n" unless S_ISDIR($st[2]);
      return ($fh, \@st);
    }

    my ($root_fh, $root_st) = open_dir_nofollow("/", "/");
    die "studio-service: / must be root-owned and not group/world-writable\n"
      if $root_st->[4] != 0 || ($root_st->[2] & 0022) != 0;
    chdir($root_fh) or die "studio-service: chdir / failed: $!\n";

    my ($var_fh, $var_st) = open_dir_nofollow("var", "/var");
    die "studio-service: /var must be root-owned and not group/world-writable\n"
      if $var_st->[4] != 0 || ($var_st->[2] & 0022) != 0;
    chdir($var_fh) or die "studio-service: chdir /var failed: $!\n";

    my ($pipedal_fh, $pipedal_st) = open_dir_nofollow("pipedal", "/var/pipedal");
    die "studio-service: /var/pipedal must not be world-writable\n"
      if ($pipedal_st->[2] & 0002) != 0;
    chdir($pipedal_fh) or die "studio-service: chdir /var/pipedal failed: $!\n";

    my ($uploads_fh, $uploads_st) = open_dir_nofollow("audio_uploads", "/var/pipedal/audio_uploads");
    my $uploads_uid = $uploads_st->[4];
    die "studio-service: /var/pipedal/audio_uploads must belong to group pipedal_d, be group-searchable, and not world-writable\n"
      if $uploads_st->[5] != $pipedal_gid || ($uploads_st->[2] & 0010) == 0 || ($uploads_st->[2] & 0002) != 0;
    die "studio-service: /var/pipedal has unexpected owner UID $pipedal_st->[4]\n"
      if $pipedal_st->[4] != 0 && $pipedal_st->[4] != $uploads_uid;

    sub allowed_owner {
      my ($uid) = @_;
      return $uid == 0 || $uid == $uploads_uid || (defined $reso_uid && $uid == $reso_uid);
    }

    chdir($uploads_fh) or die "studio-service: chdir uploads failed: $!\n";
    if (sysopen(my $pre_rm, "ResoMatcha", O_RDONLY | O_DIRECTORY | O_NOFOLLOW)) {
      my @st = stat($pre_rm) or die "studio-service: fstat failed: $!\n";
      die "studio-service: unexpected owner UID $st[4] on /var/pipedal/audio_uploads/ResoMatcha\n"
        unless allowed_owner($st[4]);
      chdir($pre_rm) or die "studio-service: chdir ResoMatcha failed: $!\n";
      for my $sub ("Source", "Target") {
        if (sysopen(my $pre_sub, $sub, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)) {
          my @sst = stat($pre_sub) or die "studio-service: fstat failed: $!\n";
          die "studio-service: unexpected owner UID $sst[4] on /var/pipedal/audio_uploads/ResoMatcha/$sub\n"
            unless allowed_owner($sst[4]);
          close($pre_sub);
        } elsif ($! != ENOENT) {
          die "studio-service: refusing unsafe entry /var/pipedal/audio_uploads/ResoMatcha/$sub: $!\n";
        }
      }
      close($pre_rm);
    } elsif ($! != ENOENT) {
      die "studio-service: refusing unsafe entry /var/pipedal/audio_uploads/ResoMatcha: $!\n";
    }

    sub ensure_pinned_dir {
      my ($parent_fh, $name, $label) = @_;
      chdir($parent_fh) or die "studio-service: chdir parent failed for $label: $!\n";
      my $fh;
      if (!sysopen($fh, $name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)) {
        die "studio-service: refusing unsafe entry $label: $!\n" unless $! == ENOENT;
        my $old_umask = umask(0077);
        my $mk_ok = mkdir($name, 0700);
        my $mk_err = $!;
        umask($old_umask);
        if (!$mk_ok && $mk_err != EEXIST) {
          die "studio-service: mkdir $label failed: $mk_err\n";
        }
        sysopen($fh, $name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
          or die "studio-service: refusing unsafe entry $label after mkdir: $!\n";
      }
      my @st = stat($fh) or die "studio-service: fstat failed on $label: $!\n";
      die "studio-service: not a directory: $label\n" unless S_ISDIR($st[2]);
      die "studio-service: unexpected owner UID $st[4] on $label\n" unless allowed_owner($st[4]);
      my $target_uid = ($st[4] == 0 && $uploads_uid != 0) ? $uploads_uid : -1;
      chown($target_uid, $pipedal_gid, $fh) == 1
        or die "studio-service: fchown failed on $label: $!\n";
      chmod(02775, $fh) == 1
        or die "studio-service: fchmod failed on $label: $!\n";
      return $fh;
    }

    my $rm_fh = ensure_pinned_dir($uploads_fh, "ResoMatcha", "/var/pipedal/audio_uploads/ResoMatcha");
    my $src_fh = ensure_pinned_dir($rm_fh, "Source", "/var/pipedal/audio_uploads/ResoMatcha/Source");
    my $tgt_fh = ensure_pinned_dir($rm_fh, "Target", "/var/pipedal/audio_uploads/ResoMatcha/Target");
    close($tgt_fh);
    close($src_fh);
    close($rm_fh);
    close($uploads_fh);
    close($pipedal_fh);
    close($var_fh);
    close($root_fh);
  '
}
