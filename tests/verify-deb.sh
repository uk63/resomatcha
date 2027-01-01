#!/bin/bash
# Verify 4-package Debian metadata, file layout, non-overlap, lintian, and optional
# isolated install/upgrade/remove/purge/PiPedal/recovery lifecycle tests without Python.
set -euo pipefail

DEB_DIR=""
ARCH=""
DEB_VER="1.0.0-1"
RUN_INSTALL=0
REQUIRE_FULL_LIFECYCLE=0
UPGRADE_DIR=""
PREVIOUS_DEB_DIR=""

usage() {
  cat <<'EOF'
Usage: tests/verify-deb.sh --deb-dir DIR [options]
  --deb-dir DIR          Directory containing resomatcha-{lv2,tools,studio,pipedal}_*.deb
  --arch ARCH            Target architecture (default: dpkg --print-architecture)
  --version VER          Debian package version (default: 1.0.0-1)
  --install-tests        Run live dpkg/apt/sudoers/account tests (requires root in isolated VM/container)
  --full-lifecycle       Require active systemd PID 1 and run full VM lifecycle tests (implies --install-tests)
  --require-systemd      Alias for --full-lifecycle
  --upgrade-dir DIR      Optional directory containing a newer revision (e.g. 1.0.0-2) for upgrade/downgrade tests
  --previous-deb-dir DIR Optional directory containing previous same-version .debs (e.g. Phase 5.9.3 1.0.0-1) for reinstall test
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --deb-dir) DEB_DIR="$2"; shift 2 ;;
    --arch) ARCH="$2"; shift 2 ;;
    --version) DEB_VER="$2"; shift 2 ;;
    --install-tests) RUN_INSTALL=1; shift ;;
    --full-lifecycle|--require-systemd) RUN_INSTALL=1; REQUIRE_FULL_LIFECYCLE=1; shift ;;
    --upgrade-dir) UPGRADE_DIR="$2"; shift 2 ;;
    --previous-deb-dir) PREVIOUS_DEB_DIR="$2"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

[[ -n "$DEB_DIR" ]] || { echo "error: --deb-dir is required" >&2; exit 2; }
if [[ -z "$ARCH" ]]; then
  ARCH=$(dpkg --print-architecture)
fi

LV2_DEB="$DEB_DIR/resomatcha-lv2_${DEB_VER}_${ARCH}.deb"
TOOLS_DEB="$DEB_DIR/resomatcha-tools_${DEB_VER}_${ARCH}.deb"
STUDIO_DEB="$DEB_DIR/resomatcha-studio_${DEB_VER}_${ARCH}.deb"
PIPEDAL_DEB="$DEB_DIR/resomatcha-pipedal_${DEB_VER}_${ARCH}.deb"

for f in "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"; do
  [[ -f "$f" ]] || { echo "FAIL: missing $f" >&2; exit 1; }
done

pass() { echo "[PASS] $*"; }
fail() { echo "[FAIL] $*" >&2; exit 1; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/resomatcha-verify-deb.XXXXXXXX")
spy_dir=''
restore_conf=''
restore_ctl=''
remove_policy=0
cleanup() {
  local rc=$?
  trap - EXIT
  trap '' HUP INT TERM
  if [[ -n "$restore_ctl" ]]; then
    if [[ -f "$restore_ctl.verifybak" ]]; then
      mv "$restore_ctl.verifybak" "$restore_ctl" || rc=1
    fi
    chmod 0755 "$restore_ctl" || rc=1
  fi
  if (( remove_policy )); then rm -f /usr/sbin/policy-rc.d || rc=1; fi
  if [[ -n "$restore_conf" ]]; then
    cp -a "$restore_conf" /etc/resomatcha/studio.conf || rc=1
  fi
  if [[ -n "$restore_conf$restore_ctl" ]]; then
    systemctl try-restart resomatcha-studio.service || rc=1
  fi
  if [[ -n "$spy_dir" ]]; then rm -rf -- "$spy_dir" || rc=1; fi
  rm -rf -- "$WORK" || rc=1
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

echo "=== 1. Inspect package metadata & dependencies ==="
lv2_deps=$(dpkg-deb -f "$LV2_DEB" Depends)
tools_deps=$(dpkg-deb -f "$TOOLS_DEB" Depends)
studio_deps=$(dpkg-deb -f "$STUDIO_DEB" Depends)
studio_sugg=$(dpkg-deb -f "$STUDIO_DEB" Suggests)
pipedal_deps=$(dpkg-deb -f "$PIPEDAL_DEB" Depends)
pipedal_sugg=$(dpkg-deb -f "$PIPEDAL_DEB" Suggests)

echo "resomatcha-lv2 Depends: $lv2_deps"
echo "resomatcha-tools Depends: $tools_deps"
echo "resomatcha-studio Depends: $studio_deps"
echo "resomatcha-studio Suggests: $studio_sugg"
echo "resomatcha-pipedal Depends: $pipedal_deps"
echo "resomatcha-pipedal Suggests: $pipedal_sugg"

for forbidden in '(^|, )python' '(^|, )golang' '(^|, )cmake' '(^|, )g\+\+' '(^|, )gcc([^a-z0-9-]|-[0-9]| |$)' '(^|, )nodejs' '(^|, )pipedal' '(^|, )lv2-dev' '(^|, )libssl-dev' '(^|, )bash-completion' '(^|, )zsh' '(^|, )fish'; do
  for d in "$lv2_deps" "$tools_deps" "$studio_deps" "$pipedal_deps"; do
    if printf '%s\n' "$d" | grep -qiE "$forbidden"; then
      fail "Forbidden runtime dependency '$forbidden' found in: $d"
    fi
  done
done
pass "No forbidden runtime dependencies (Python/Go/CMake/compilers/Node/PiPedal/SDK/shells)"

if printf '%s\n' "$lv2_deps" | grep -qiE 'resomatcha-|systemd|sudo|alsa'; then
  fail "resomatcha-lv2 has unexpected dependency: $lv2_deps"
fi
if printf '%s\n' "$tools_deps" | grep -qiE 'resomatcha-|systemd|sudo|alsa|lv2'; then
  fail "resomatcha-tools has unexpected dependency: $tools_deps"
fi
if ! printf '%s\n' "$studio_deps" | grep -Fq "resomatcha-tools (= ${DEB_VER})"; then
  fail "resomatcha-studio must depend on resomatcha-tools (= ${DEB_VER}), got: $studio_deps"
fi
if ! printf '%s\n' "$studio_deps" | grep -qw 'adduser'; then
  fail "resomatcha-studio must depend on adduser, got: $studio_deps"
fi
if printf '%s\n' "$studio_deps" | grep -qiE 'resomatcha-lv2|resomatcha-pipedal|sudo|alsa-utils'; then
  fail "resomatcha-studio must not require LV2, PiPedal, sudo, or alsa-utils: $studio_deps"
fi
if ! printf '%s\n' "$pipedal_deps" | grep -Fq "resomatcha-studio (= ${DEB_VER})"; then
  fail "resomatcha-pipedal must depend on resomatcha-studio (= ${DEB_VER}), got: $pipedal_deps"
fi
for req in sudo alsa-utils; do
  if ! printf '%s\n' "$pipedal_deps" | grep -qw "$req"; then
    fail "resomatcha-pipedal must depend on $req, got: $pipedal_deps"
  fi
done
if printf '%s\n' "$pipedal_deps" | grep -qi 'resomatcha-lv2'; then
  fail "resomatcha-pipedal must not require resomatcha-lv2: $pipedal_deps"
fi
pass "4-package dependency boundaries verified"

echo "=== 2. Verify contents, permissions, zero overlap, and retired setup absence ==="
list_files() {
  dpkg-deb -c "$1" | awk '$1 ~ /^-/ {print $6}' | sed 's|^\./||' | sort
}
list_files "$LV2_DEB" > "$WORK/lv2.files"
list_files "$TOOLS_DEB" > "$WORK/tools.files"
list_files "$STUDIO_DEB" > "$WORK/studio.files"
list_files "$PIPEDAL_DEB" > "$WORK/pipedal.files"

check_overlap() {
  local dup
  dup=$(comm -12 "$1" "$2")
  if [[ -n "$dup" ]]; then
    fail "File overlap between $1 and $2: $dup"
  fi
}
check_overlap "$WORK/lv2.files" "$WORK/tools.files"
check_overlap "$WORK/lv2.files" "$WORK/studio.files"
check_overlap "$WORK/lv2.files" "$WORK/pipedal.files"
check_overlap "$WORK/tools.files" "$WORK/studio.files"
check_overlap "$WORK/tools.files" "$WORK/pipedal.files"
check_overlap "$WORK/studio.files" "$WORK/pipedal.files"
pass "Zero file ownership overlap across all 4 packages"

if grep -Eq 'resomatcha-setup|studio-service\.sh|uninstall\.sh|studio-conf\.sh|deploy/lib|usr/bin/resomatcha-(ir|capture|quality|library)$' "$WORK"/*.files; then
  fail "Retired resomatcha-setup, legacy CLI, or source-only deploy helper found in package contents"
fi
pass "Retired resomatcha-setup, legacy CLIs, and source-only deploy helpers completely absent from all 4 packages"

# Verify embedded standalone maintainer scripts inside each .deb have no unexpanded markers and valid POSIX sh syntax.
for pkg_deb in "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"; do
  ctrl_dir="$WORK/ctrl-$(basename "$pkg_deb" .deb)"
  dpkg-deb -e "$pkg_deb" "$ctrl_dir"
  for mscript in preinst postinst prerm postrm; do
    if [[ -f "$ctrl_dir/$mscript" ]]; then
      if grep -Fq '#RESOMATCHA_STUDIO_CONF_PARSER#' "$ctrl_dir/$mscript"; then
        fail "Unexpanded studio.conf parser marker in $(basename "$pkg_deb") $mscript"
      fi
      sh -n "$ctrl_dir/$mscript" || fail "POSIX sh syntax error in $(basename "$pkg_deb") $mscript"
    fi
  done
done
for spec in \
  "$(basename "$STUDIO_DEB" .deb):preinst" \
  "$(basename "$STUDIO_DEB" .deb):prerm" \
  "$(basename "$TOOLS_DEB" .deb):preinst" \
  "$(basename "$TOOLS_DEB" .deb):prerm" \
  "$(basename "$PIPEDAL_DEB" .deb):preinst" \
  "$(basename "$PIPEDAL_DEB" .deb):prerm" \
  "$(basename "$PIPEDAL_DEB" .deb):postinst"; do
  pkg_base="${spec%%:*}"
  ms="${spec#*:}"
  grep -Fq 'parse_studio_conf_var()' "$WORK/ctrl-$pkg_base/$ms" || fail "Missing expanded parse_studio_conf_var in $pkg_base $ms"
done
pass "Standalone expanded Debian maintainer scripts verified across all 4 packages"

grep -qx 'usr/lib/lv2/ResoMatcha.lv2/manifest.ttl' "$WORK/lv2.files" || fail "missing manifest.ttl"
grep -qx 'usr/lib/lv2/ResoMatcha.lv2/plugin.ttl' "$WORK/lv2.files" || fail "missing plugin.ttl"
grep -qx 'usr/lib/lv2/ResoMatcha.lv2/resomatcha.so' "$WORK/lv2.files" || fail "missing resomatcha.so"

for item in \
  usr/bin/resomatcha \
  usr/libexec/resomatcha/resomatcha-dsp \
  usr/share/bash-completion/completions/resomatcha \
  usr/share/zsh/vendor-completions/_resomatcha \
  usr/share/fish/vendor_completions.d/resomatcha.fish; do
  grep -qx "$item" "$WORK/tools.files" || fail "missing $item in resomatcha-tools"
done

for item in \
  etc/resomatcha/studio.conf \
  usr/bin/resomatcha-studio \
  usr/lib/systemd/system/resomatcha-studio.service \
  usr/lib/tmpfiles.d/resomatcha-studio.conf; do
  grep -qx "$item" "$WORK/studio.files" || fail "missing $item in resomatcha-studio"
done

for item in \
  usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf \
  usr/lib/tmpfiles.d/resomatcha-pipedal.conf \
  usr/libexec/resomatcha/resomatcha-audio-ctl \
  usr/share/resomatcha/pipedal.sudoers; do
  grep -qx "$item" "$WORK/pipedal.files" || fail "missing $item in resomatcha-pipedal"
done
if grep -q 'etc/sudoers.d/' "$WORK/pipedal.files"; then
  fail "resomatcha-pipedal must not ship /etc/sudoers.d/* as a dpkg conffile"
fi
pass "All expected files present in standard Debian paths"

mkdir -p "$WORK/extract-studio" "$WORK/ctrl-studio" "$WORK/extract-pipedal" "$WORK/ctrl-pipedal"
dpkg-deb -x "$STUDIO_DEB" "$WORK/extract-studio"
dpkg-deb -e "$STUDIO_DEB" "$WORK/ctrl-studio"
dpkg-deb -x "$PIPEDAL_DEB" "$WORK/extract-pipedal"
dpkg-deb -e "$PIPEDAL_DEB" "$WORK/ctrl-pipedal"

grep -qx '/etc/resomatcha/studio.conf' "$WORK/ctrl-studio/conffiles" || fail "studio.conf not registered as conffile"
if [[ -f "$WORK/ctrl-pipedal/conffiles" ]] && grep -q 'sudoers' "$WORK/ctrl-pipedal/conffiles"; then
  fail "sudoers must not be listed in resomatcha-pipedal conffiles"
fi
for textfile in \
  "$WORK/extract-studio/usr/lib/systemd/system/resomatcha-studio.service" \
  "$WORK/extract-studio/etc/resomatcha/studio.conf" \
  "$WORK/extract-pipedal/usr/libexec/resomatcha/resomatcha-audio-ctl" \
  "$WORK/extract-pipedal/usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf" \
  "$WORK/extract-pipedal/usr/share/resomatcha/pipedal.sudoers"; do
  if grep -Eq '/opt/resomatcha|resomatcha-setup' "$textfile"; then
    fail "Unexpected legacy /opt/resomatcha or resomatcha-setup reference in $textfile"
  fi
done
if ! grep -Fq '/usr/libexec/resomatcha/resomatcha-audio-ctl' "$WORK/extract-pipedal/usr/libexec/resomatcha/resomatcha-audio-ctl"; then
  fail "resomatcha-audio-ctl does not reference /usr/libexec/resomatcha/resomatcha-audio-ctl"
fi
if ! grep -qx 'Environment=RESOMATCHA_PIPEDAL_INTEGRATION=0' "$WORK/extract-studio/usr/lib/systemd/system/resomatcha-studio.service"; then
  fail "resomatcha-studio.service missing Environment=RESOMATCHA_PIPEDAL_INTEGRATION=0"
fi
dropin_file="$WORK/extract-pipedal/usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf"
if ! grep -qx 'Environment=RESOMATCHA_PIPEDAL_INTEGRATION=1' "$dropin_file"; then
  fail "10-pipedal.conf missing Environment=RESOMATCHA_PIPEDAL_INTEGRATION=1"
fi
line_integ=$(grep -n '^Environment=RESOMATCHA_PIPEDAL_INTEGRATION=1$' "$dropin_file" | head -n 1 | cut -d: -f1)
line_envfile=$(grep -n '^EnvironmentFile=-/etc/resomatcha/studio.conf$' "$dropin_file" | tail -n 1 | cut -d: -f1)
if [[ -z "$line_integ" || -z "$line_envfile" || "$line_envfile" -le "$line_integ" ]]; then
  fail "10-pipedal.conf must re-read EnvironmentFile=-/etc/resomatcha/studio.conf after RESOMATCHA_PIPEDAL_INTEGRATION=1"
fi
pass "Conffile rules, non-conffile sudoers template, RESOMATCHA_PIPEDAL_INTEGRATION defaults/precedence, and path unification verified"

# Verify full-install archive if present.
tarball=$(find "$DEB_DIR" -maxdepth 1 -name "resomatcha-v*-debian13-${ARCH}*.tar.gz" | head -n 1 || true)
if [[ -n "$tarball" ]]; then
  mkdir -p "$WORK/tar-extract"
  tar -xzf "$tarball" -C "$WORK/tar-extract"
  inner=$(find "$WORK/tar-extract" -mindepth 1 -maxdepth 1 -type d | head -n 1)
  [[ -n "$inner" ]] || fail "Archive did not contain a top-level directory"
  (cd "$inner" && sha256sum -c SHA256SUMS)
  for pkg in resomatcha-lv2 resomatcha-tools resomatcha-studio resomatcha-pipedal; do
    [[ -f "$inner/${pkg}_${DEB_VER}_${ARCH}.deb" ]] || fail "Archive missing ${pkg}_${DEB_VER}_${ARCH}.deb"
  done
  pass "Full-install 4-package tarball verified: $(basename "$tarball")"
fi

LINTIAN_STATUS="SKIPPED (lintian not installed)"
if command -v lintian >/dev/null 2>&1; then
  echo "=== 3. Running lintian ==="
  lintian --info --display-info "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB" || true
  if lintian --fail-on error "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"; then
    LINTIAN_STATUS="EXECUTED_PASS (0 errors)"
    pass "lintian reported zero errors across all 4 packages"
  else
    fail "lintian reported errors"
  fi
fi

print_scope_summary() {
  local mode="$1"
  local container_status="$2"
  local systemd_status="$3"
  echo ""
  echo "=== Verification Scope Summary (mode: ${mode}) ==="
  echo "  1. Static package verification  : EXECUTED_PASS (lintian: ${LINTIAN_STATUS})"
  echo "  2. Non-systemd container tests  : ${container_status}"
  echo "  3. Full systemd VM lifecycle    : ${systemd_status}"
  echo "  4. Real PiPedal & ALSA hardware : NOT_EXECUTED (requires real PiPedal host and ALSA hardware)"
}

if [[ "$RUN_INSTALL" -ne 1 ]]; then
  print_scope_summary \
    "static-only" \
    "SKIPPED (--install-tests not specified)" \
    "SKIPPED (--install-tests / --full-lifecycle not specified)"
  echo "STATIC DEBIAN PACKAGE VERIFICATION COMPLETE"
  exit 0
fi

[[ "$(id -u)" -eq 0 ]] || fail "--install-tests requires root in an isolated Linux environment"
if [[ "$REQUIRE_FULL_LIFECYCLE" -eq 1 && ! -d /run/systemd/system ]]; then
  fail "--full-lifecycle requires active systemd PID 1 (/run/systemd/system not present)"
fi

echo "=== 4. Isolated live installation & lifecycle tests ==="
dpkg --purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2 2>/dev/null || true
if getent passwd resomatcha >/dev/null 2>&1; then userdel resomatcha 2>/dev/null || true; fi
if getent group resomatcha >/dev/null 2>&1; then groupdel resomatcha 2>/dev/null || true; fi

# 4a. Standalone LV2 install & discovery (default LV2_PATH).
apt-get install -y --no-install-recommends "$LV2_DEB"
test -f /usr/lib/lv2/ResoMatcha.lv2/resomatcha.so || fail "LV2 binary missing after install"
if command -v lv2info >/dev/null 2>&1; then
  unset LV2_PATH || true
  lv2ls | grep -qx 'urn:resomatcha:lv2' || fail "lv2ls did not discover urn:resomatcha:lv2 on default path"
  port_count=$(lv2info urn:resomatcha:lv2 | grep -cE '^[[:space:]]+Port [0-9]+:')
  [[ "$port_count" -eq 21 ]] || fail "Expected 21 LV2 ports, got $port_count"
  pass "LV2 standalone install discovered by Lilv (21 ports on default LV2_PATH)"
fi
dpkg --purge resomatcha-lv2

# 4b. Standalone tools install & execution without Python/PATH, plus completion byte-identity.
apt-get install -y --no-install-recommends "$TOOLS_DEB"
env PATH= /usr/bin/resomatcha --version | grep -q '^resomatcha ' || fail "resomatcha --version failed"
printf 'GTP1 83 1 1\n1 2 3 4\n' > "$WORK/sample.gtprofile"
env PATH= /usr/bin/resomatcha library inspect "$WORK/sample.gtprofile" >/dev/null
printf 'GTP3 36\n' > "$WORK/guided.gtprofile"
opens=(40 45 50 55 59 64)
for idx in $(seq 0 35); do
  midi=$((opens[idx / 6] + idx % 6))
  printf 'NOTE %d %d 0.1 9918\n' "$((idx + 1))" "$midi" >> "$WORK/guided.gtprofile"
  awk 'BEGIN { for (j = 0; j < 9918; j++) print 1 }' >> "$WORK/guided.gtprofile"
done
q_lines=$(env PATH= /usr/bin/resomatcha quality "$WORK/guided.gtprofile" | wc -l)
[[ "$q_lines" -eq 37 ]] || fail "Expected 37 CSV lines from resomatcha quality, got $q_lines"
env PATH= /usr/bin/resomatcha ir "$WORK/sample.gtprofile" "$WORK/sample.gtprofile" -o "$WORK/out.wav" \
  --algorithm enhanced --rate 48000 --weight 100 --regularization-floor -40 --gain-safety trim --max-correction 12 >/dev/null
test -s "$WORK/out.wav" || fail "resomatcha ir failed to write WAV"
cmp <(env PATH= /usr/bin/resomatcha completion bash) /usr/share/bash-completion/completions/resomatcha \
  || fail "installed Bash completion differs from resomatcha completion bash"
cmp <(env PATH= /usr/bin/resomatcha completion zsh) /usr/share/zsh/vendor-completions/_resomatcha \
  || fail "installed Zsh completion differs from resomatcha completion zsh"
cmp <(env PATH= /usr/bin/resomatcha completion fish) /usr/share/fish/vendor_completions.d/resomatcha.fish \
  || fail "installed Fish completion differs from resomatcha completion fish"
pass "Standalone resomatcha-tools install, execution, and shell completion match verified without PATH or Python"

# 4c. Account, group, and studio.conf safety checks (all rejected cleanly without mutating unrelated state!).
# 4c-1. Incompatible existing human account (UID > SYS_UID_MAX).
useradd --uid 1099 --no-create-home --home-dir /tmp/unrelated --shell /bin/bash --comment "Unrelated Human" resomatcha
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  fail "resomatcha-studio must refuse incompatible existing resomatcha account"
fi
[[ "$(getent passwd resomatcha | cut -d: -f3,6,7)" == "1099:/tmp/unrelated:/bin/bash" ]] || fail "incompatible existing account was modified!"
userdel resomatcha
groupdel resomatcha 2>/dev/null || true

# 4c-2. Existing non-system group collision (GID > SYS_GID_MAX, no user).
groupadd --gid 1099 resomatcha
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  fail "resomatcha-studio must refuse non-system existing resomatcha group"
fi
[[ "$(getent group resomatcha | cut -d: -f3)" == "1099" ]] || fail "incompatible existing group was modified!"
groupdel resomatcha

# 4c-3. System UID with login-capable shell (/bin/sh).
groupadd --system resomatcha
useradd --system --no-create-home --home-dir /nonexistent --shell /bin/sh --gid resomatcha --comment "ResoMatcha Studio" resomatcha
passwd -l resomatcha >/dev/null 2>&1 || true
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  fail "resomatcha-studio must refuse login-capable resomatcha shell (/bin/sh)"
fi
[[ "$(getent passwd resomatcha | cut -d: -f7)" == "/bin/sh" ]] || fail "login-capable account shell was modified!"

# 4c-4. System UID with unlocked password (not 'L').
usermod --shell /usr/sbin/nologin resomatcha
printf 'resomatcha:TemporaryTestPass123!\n' | chpasswd
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  fail "resomatcha-studio must refuse unlocked resomatcha password"
fi
[[ "$(passwd -S resomatcha | awk '{print $2}')" == "P" ]] || fail "unlocked password status was modified!"
passwd -l resomatcha >/dev/null 2>&1

# 4c-5. System account with unexpected supplementary group (e.g. sudo or audio).
getent group audio >/dev/null || groupadd --system audio
usermod -aG audio resomatcha
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  fail "resomatcha-studio must refuse resomatcha account belonging to extra supplementary groups"
fi
id -nG resomatcha | grep -qw 'audio' || fail "unexpected supplementary group was modified!"
userdel resomatcha
groupdel resomatcha 2>/dev/null || true

# 4c-6. Duplicate UID in /etc/passwd.
groupadd --system resomatcha
useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --gid resomatcha --comment "ResoMatcha Studio" resomatcha
passwd -l resomatcha >/dev/null 2>&1
dup_uid=$(id -u resomatcha)
dup_gid=$(id -g resomatcha)
cp -p /etc/passwd "$WORK/passwd.bak"
printf 'resomatcha-dup-test:x:%s:%s:Dup UID Test:/nonexistent:/usr/sbin/nologin\n' "$dup_uid" "$dup_gid" >> /etc/passwd
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  mv -f "$WORK/passwd.bak" /etc/passwd
  fail "resomatcha-studio must refuse duplicate UID in /etc/passwd"
fi
mv -f "$WORK/passwd.bak" /etc/passwd
userdel resomatcha
groupdel resomatcha 2>/dev/null || true

# 4c-7. Symlink /etc/resomatcha/studio.conf must be rejected cleanly.
mkdir -p /etc/resomatcha
printf 'RESOMATCHA_STUDIO_PORT=8085\n' > "$WORK/real-studio.conf"
ln -sf "$WORK/real-studio.conf" /etc/resomatcha/studio.conf
if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then
  rm -f /etc/resomatcha/studio.conf
  fail "resomatcha-studio must refuse symlink /etc/resomatcha/studio.conf"
fi
rm -f /etc/resomatcha/studio.conf
pass "Account/group collisions (human UID, group GID, login shell, unlocked password, extra group, duplicate UID) and symlink studio.conf rejected without modification"

# 4d. Standalone Studio install (without LV2, without PiPedal, without sudo/alsa-utils).
apt-get install -y --no-install-recommends "$STUDIO_DEB"
getent passwd resomatcha >/dev/null || fail "resomatcha user was not created on resomatcha-studio install"
getent group resomatcha >/dev/null || fail "resomatcha group was not created on resomatcha-studio install"
[[ "$(getent passwd resomatcha | cut -d: -f6)" == "/nonexistent" ]] || fail "wrong home for resomatcha"
[[ "$(getent passwd resomatcha | cut -d: -f7)" == "/usr/sbin/nologin" ]] || fail "wrong shell for resomatcha"
[[ "$(passwd -S resomatcha | awk '{print $2}')" == "L" ]] || fail "resomatcha password not locked"
[[ "$(id -nG resomatcha)" == "resomatcha" ]] || fail "resomatcha should belong only to group resomatcha, got: $(id -nG resomatcha)"
[[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "resomatcha-studio must not create sudoers"
[[ ! -e /usr/libexec/resomatcha/resomatcha-audio-ctl ]] || fail "resomatcha-studio must not install audio-ctl"
if [[ -d /run/systemd/system ]]; then
  if systemctl is-enabled --quiet resomatcha-studio.service 2>/dev/null; then
    fail "Fresh deb install must not enable resomatcha-studio.service"
  fi
  if systemctl is-active --quiet resomatcha-studio.service 2>/dev/null; then
    fail "Fresh deb install must not start resomatcha-studio.service"
  fi
fi

# Manual launch works without PiPedal or resomatcha-audio-ctl!
mkdir -p "$WORK/manual-lib"
RESOMATCHA_STUDIO_QUIET=1 RESOMATCHA_STATE_FILE="$WORK/manual-paused.json" \
  /usr/bin/resomatcha-studio --host 127.0.0.1 --port 18085 --library-dir "$WORK/manual-lib" &
manual_pid=$!
ready=0
for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18085/api/health >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.1
done
kill "$manual_pid" 2>/dev/null || true
wait "$manual_pid" 2>/dev/null || true
[[ "$ready" -eq 1 ]] || fail "Manual Studio launch failed without PiPedal/audio-ctl"
pass "Standalone Studio install: account created, service disabled, no sudoers, manual launch works without PiPedal"

# 4e. Without PiPedal installed, resomatcha-pipedal must cleanly refuse to install!
if ! getent group pipedal_d >/dev/null 2>&1 && [[ ! -d /var/pipedal/audio_uploads ]]; then
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal must refuse install when PiPedal (pipedal_d / /var/pipedal/audio_uploads) is absent"
  fi
  dpkg --purge resomatcha-pipedal 2>/dev/null || true
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "failed pipedal install left sudoers behind"
  pass "resomatcha-pipedal cleanly refuses install when PiPedal is absent"
fi

# 4f. Install LV2 alongside tools + studio.
apt-get install -y --no-install-recommends "$LV2_DEB"

# 4g. Full systemd + PiPedal integration + cross-UID + sudoers + policy-rc.d + upgrade/remove/purge tests.
if [[ -d /run/systemd/system ]]; then
  wait_studio_http() {
    local port="$1"
    for _ in $(seq 1 40); do
      if curl -fsS "http://127.0.0.1:${port}/api/health" >/dev/null 2>&1; then
        return 0
      fi
      sleep 0.1
    done
    fail "Studio failed to become ready on 127.0.0.1:${port}"
  }

  # Enable & start standalone Studio via standard systemctl (NO PiPedal yet!)
  systemctl enable --now resomatcha-studio.service
  systemctl is-enabled --quiet resomatcha-studio.service || fail "standalone studio not enabled"
  systemctl is-active --quiet resomatcha-studio.service || fail "standalone studio not active"
  wait_studio_http 8085
  systemctl show -p Environment --value resomatcha-studio.service | grep -Fq 'RESOMATCHA_PIPEDAL_INTEGRATION=0' \
    || fail "standalone Studio unit missing RESOMATCHA_PIPEDAL_INTEGRATION=0"
  curl -fsS http://127.0.0.1:8085/api/meta | grep -Fq '"/var/lib/resomatcha-studio/profiles"' \
    || fail "standalone Studio did not use /var/lib/resomatcha-studio/profiles"
  curl -fsS http://127.0.0.1:8085/api/meta | grep -Fq '"pipedal_integration":false' \
    || fail "standalone Studio /api/meta did not report pipedal_integration=false"
  st_standalone=$(curl -fsS http://127.0.0.1:8085/api/live/status)
  printf '%s' "$st_standalone" | grep -Fq '"pipedal_integration":false' \
    || fail "standalone Studio /api/live/status missing pipedal_integration=false: $st_standalone"
  printf '%s' "$st_standalone" | grep -Fq '"pipedal_state":"unavailable"' \
    || fail "standalone Studio /api/live/status missing pipedal_state=unavailable: $st_standalone"
  [[ -z "$(systemctl show -p SupplementaryGroups --value resomatcha-studio.service)" ]] \
    || fail "standalone Studio should have no SupplementaryGroups"
  journalctl -u resomatcha-studio.service -n 5 --no-pager >/dev/null || fail "journalctl check failed"
  # Seed a standalone profile to prove adding resomatcha-pipedal never moves or deletes it.
  mkdir -p /var/lib/resomatcha-studio/profiles/Source
  printf 'GTP1 83 1 1\n1 2 3 4\n' > /var/lib/resomatcha-studio/profiles/Source/keep-standalone.gtprofile
  chown -R resomatcha:resomatcha /var/lib/resomatcha-studio/profiles
  pass "Standalone Studio systemd service active (integration=0, pipedal_state=unavailable) on /var/lib/resomatcha-studio/profiles"

  # Provision mock PiPedal (pipedal_d, mockpipedal, /var/pipedal/audio_uploads, pipedald.service).
  getent group pipedal_d >/dev/null || groupadd --system pipedal_d
  getent group audio >/dev/null || groupadd --system audio
  if ! getent passwd mockpipedal >/dev/null; then
    useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --gid pipedal_d mockpipedal
  fi
  mkdir -p /var/pipedal/audio_uploads
  chown mockpipedal:pipedal_d /var/pipedal/audio_uploads
  chmod 0755 /var/pipedal/audio_uploads
  cat > /etc/systemd/system/pipedald.service <<'EOF'
[Unit]
Description=Mock PiPedal Service for ResoMatcha Verification
[Service]
Type=simple
User=mockpipedal
Group=pipedal_d
ExecStart=/bin/sleep infinity
Restart=no
[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl start pipedald.service
  systemctl is-active --quiet pipedald.service || fail "mock pipedald failed to start"

  # Duplicate and unrecognized sudoers conflicts must block resomatcha-pipedal install!
  if [[ -d /etc/sudoers.d ]]; then
    printf 'resomatcha ALL=(root) NOPASSWD: /usr/bin/systemctl stop pipedald\n' > /etc/sudoers.d/conflict-test
    chmod 0440 /etc/sudoers.d/conflict-test
    if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
      rm -f /etc/sudoers.d/conflict-test
      fail "resomatcha-pipedal must reject duplicate/conflicting sudoers rules"
    fi
    rm -f /etc/sudoers.d/conflict-test
    dpkg --purge resomatcha-pipedal 2>/dev/null || true

    printf '# Managed by resomatcha-pipedal (spoofed unmanaged file)\nDefaults:resomatcha env_reset\n' > /etc/sudoers.d/resomatcha-studio
    chmod 0440 /etc/sudoers.d/resomatcha-studio
    if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
      rm -f /etc/sudoers.d/resomatcha-studio
      fail "resomatcha-pipedal must reject pre-existing unmanaged /etc/sudoers.d/resomatcha-studio even with header comment"
    fi
    grep -Fq 'spoofed unmanaged file' /etc/sudoers.d/resomatcha-studio || fail "unmanaged sudoers file was modified or deleted!"
    rm -f /etc/sudoers.d/resomatcha-studio
    dpkg --purge resomatcha-pipedal 2>/dev/null || true
    pass "Conflicting/duplicate and pre-existing unmanaged sudoers rejected cleanly without overwrite or deletion"
  fi

  # Stamp fault-injection suite on FRESH install (directory creation, write failure, commit mv failure, post-failure remove/purge):
  mkdir -p "$WORK/fail-mv"
  cat > "$WORK/fail-mv/mv" <<'EOF'
#!/bin/sh
for a in "$@"; do last="$a"; done
if [ "$last" = "/var/lib/resomatcha-pipedal/sudoers.sha256" ]; then
  echo "injected mv failure for $last" >&2
  exit 1
fi
exec /usr/bin/mv "$@"
EOF
  chmod 0755 "$WORK/fail-mv/mv"

  check_no_sudoers_tmp() {
    if find /etc/sudoers.d /var/lib/resomatcha-pipedal /tmp -maxdepth 1 \
      \( -name '.resomatcha-studio.*' -o -name '.sudoers.sha256.*' -o -name 'resomatcha-sudoers-prev.*' \) 2>/dev/null | grep -q .; then
      fail "Leftover temporary/backup sudoers/stamp files detected!"
    fi
  }

  # 1) Fresh install: stamp directory creation failure (regular file blocking /var/lib/resomatcha-pipedal)
  rm -rf /var/lib/resomatcha-pipedal
  printf 'blocker\n' > /var/lib/resomatcha-pipedal
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    rm -f /var/lib/resomatcha-pipedal
    fail "resomatcha-pipedal fresh install must fail when /var/lib/resomatcha-pipedal is a regular file"
  fi
  [[ ! -e /etc/sudoers.d/resomatcha-studio && ! -L /etc/sudoers.d/resomatcha-studio ]] \
    || fail "stamp dir creation failure left sudoers behind!"
  check_no_sudoers_tmp
  # Post-failure remove & purge must succeed cleanly without touching unrelated blocker or leaving sudoers.
  dpkg -r resomatcha-pipedal
  dpkg --purge resomatcha-pipedal
  test -f /var/lib/resomatcha-pipedal || fail "purge unexpectedly deleted unrelated file at /var/lib/resomatcha-pipedal"
  rm -f /var/lib/resomatcha-pipedal

  # 2) Fresh install: stamp write failure (read-only bind mount on /var/lib/resomatcha-pipedal)
  mkdir -p /var/lib/resomatcha-pipedal
  chown root:root /var/lib/resomatcha-pipedal
  chmod 0700 /var/lib/resomatcha-pipedal
  mount --bind /var/lib/resomatcha-pipedal /var/lib/resomatcha-pipedal
  mount -o remount,ro,bind /var/lib/resomatcha-pipedal
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    umount /var/lib/resomatcha-pipedal || true
    fail "resomatcha-pipedal fresh install must fail when stamp dir is read-only"
  fi
  umount /var/lib/resomatcha-pipedal
  [[ ! -e /etc/sudoers.d/resomatcha-studio && ! -L /etc/sudoers.d/resomatcha-studio ]] \
    || fail "stamp write failure left sudoers behind!"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  test -f /etc/sudoers.d/resomatcha-studio || fail "dpkg --configure -a did not recover after stamp write failure"
  test -f /var/lib/resomatcha-pipedal/sudoers.sha256 || fail "stamp missing after recovery"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --purge resomatcha-pipedal

  # 3) Fresh install: stamp commit (mv) failure -> MUST roll back newly installed sudoers!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  if PATH="$WORK/fail-mv:$PATH" dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal fresh install must fail when stamp commit mv fails"
  fi
  [[ ! -e /etc/sudoers.d/resomatcha-studio && ! -L /etc/sudoers.d/resomatcha-studio ]] \
    || fail "stamp commit failure on fresh install left active sudoers behind!"
  [[ ! -e /var/lib/resomatcha-pipedal/sudoers.sha256 ]] \
    || fail "stamp unexpectedly exists after failed commit"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  test -f /etc/sudoers.d/resomatcha-studio || fail "dpkg --configure -a did not recover after stamp commit failure"
  test -f /var/lib/resomatcha-pipedal/sudoers.sha256 || fail "stamp missing after commit recovery"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --purge resomatcha-pipedal
  # 3b) Fresh install: SIGTERM between sudoers commit and stamp commit -> MUST roll back sudoers & recover via dpkg --configure -a!
  mkdir -p "$WORK/sigterm-visudo"
  cat > "$WORK/sigterm-visudo/visudo" <<'EOF'
#!/bin/sh
if [ "$1" = "-c" ] && [ "$#" -eq 1 ]; then
  kill -TERM "$PPID"
  exit 0
fi
exec /usr/sbin/visudo "$@"
EOF
  chmod 0755 "$WORK/sigterm-visudo/visudo"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  if PATH="$WORK/sigterm-visudo:$PATH" dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal fresh install must fail when interrupted by SIGTERM mid-commit"
  fi
  [[ ! -e /etc/sudoers.d/resomatcha-studio && ! -L /etc/sudoers.d/resomatcha-studio ]] \
    || fail "SIGTERM mid-commit on fresh install left active sudoers behind!"
  [[ ! -e /var/lib/resomatcha-pipedal/sudoers.sha256 ]] \
    || fail "SIGTERM mid-commit left unexpected stamp behind!"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  test -f /etc/sudoers.d/resomatcha-studio || fail "dpkg --configure -a did not recover after fresh SIGTERM"
  test -f /var/lib/resomatcha-pipedal/sudoers.sha256 || fail "stamp missing after fresh SIGTERM recovery"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --purge resomatcha-pipedal
  pass "Fresh install stamp failures (dir creation, RO write, commit mv, mid-commit SIGTERM) left zero sudoers/temps and recovered via dpkg --configure -a & remove/purge"

  # Mid-install failure during FRESH resomatcha-pipedal install (symlink & unrelated UID in shared library)
  # MUST fail WITHOUT leaving /etc/sudoers.d/resomatcha-studio behind or touching pre-existing files,
  # then recover via dpkg --configure -a!
  mkdir -p /var/pipedal/audio_uploads/ResoMatcha
  chown nobody:nogroup /var/pipedal/audio_uploads/ResoMatcha
  apt-get install -y --no-install-recommends sudo alsa-utils >/dev/null
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal fresh install must reject ResoMatcha dir owned by unrelated UID"
  fi
  [[ "$(stat -c '%U:%G' /var/pipedal/audio_uploads/ResoMatcha)" == "nobody:nogroup" ]] \
    || fail "unrelated UID directory ownership was unexpectedly mutated!"
  if [[ -e /etc/sudoers.d/resomatcha-studio || -L /etc/sudoers.d/resomatcha-studio ]]; then
    fail "Failed fresh resomatcha-pipedal install (unrelated UID) left active sudoers behind!"
  fi
  chown mockpipedal:pipedal_d /var/pipedal/audio_uploads/ResoMatcha
  mkdir -p /var/pipedal/audio_uploads/ResoMatcha/Target
  chown mockpipedal:pipedal_d /var/pipedal/audio_uploads/ResoMatcha/Target
  printf 'GTP1 83 1 1\n1 2 3 4\n' > /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile
  chown mockpipedal:mockpipedal /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile 2>/dev/null \
    || chown mockpipedal:pipedal_d /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile
  chmod 0600 /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile
  had_src_dir=0
  if [[ -d /var/pipedal/audio_uploads/ResoMatcha/Source && ! -L /var/pipedal/audio_uploads/ResoMatcha/Source ]]; then
    mv /var/pipedal/audio_uploads/ResoMatcha/Source /var/pipedal/audio_uploads/ResoMatcha/Source.pretest
    had_src_dir=1
  fi
  ln -sfn /tmp /var/pipedal/audio_uploads/ResoMatcha/Source
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    rm -f /var/pipedal/audio_uploads/ResoMatcha/Source
    [[ "$had_src_dir" -eq 1 ]] && mv /var/pipedal/audio_uploads/ResoMatcha/Source.pretest /var/pipedal/audio_uploads/ResoMatcha/Source
    fail "resomatcha-pipedal fresh install must fail when shared library subdir is a symlink"
  fi
  if [[ -e /etc/sudoers.d/resomatcha-studio || -L /etc/sudoers.d/resomatcha-studio ]]; then
    fail "Failed fresh resomatcha-pipedal install left active /etc/sudoers.d/resomatcha-studio behind!"
  fi
  rm -f /var/pipedal/audio_uploads/ResoMatcha/Source
  if [[ "$had_src_dir" -eq 1 ]]; then
    mv /var/pipedal/audio_uploads/ResoMatcha/Source.pretest /var/pipedal/audio_uploads/ResoMatcha/Source
  fi
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  test -f /etc/sudoers.d/resomatcha-studio || fail "dpkg --configure -a did not install sudoers after fixing shared dir"
  [[ "$(stat -c '%a' /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile)" == "600" ]] \
    || fail "ensure_shared_dirs recursively modified pre-existing profile permissions!"
  rm -f /var/pipedal/audio_uploads/ResoMatcha/Target/untouched-existing.gtprofile
  pass "FD-pinned ensure_shared_dirs rejected unrelated UID and symlink, preserved existing file modes, and recovered via dpkg --configure -a"

  # Re-verify full installed state after recovery (same checks as fresh install).
  test -f /etc/sudoers.d/resomatcha-studio || fail "sudoers missing after resomatcha-pipedal install"
  [[ "$(stat -c '%U:%G %a' /etc/sudoers.d/resomatcha-studio)" == "root:root 440" ]] || fail "wrong sudoers owner/mode"
  visudo -c >/dev/null || fail "visudo -c failed"
  # Dedicated account itself must NOT be permanently added to pipedal_d or audio!
  [[ "$(id -nG resomatcha)" == "resomatcha" ]] || fail "resomatcha account was permanently mutated: $(id -nG resomatcha)"
  # Service process MUST have SupplementaryGroups=pipedal_d audio, RESOMATCHA_PIPEDAL_INTEGRATION=1, and /var/pipedal/audio_uploads/ResoMatcha!
  sgroups=$(systemctl show -p SupplementaryGroups --value resomatcha-studio.service)
  printf '%s\n' "$sgroups" | grep -qw 'pipedal_d' || fail "pipedal_d missing from SupplementaryGroups: $sgroups"
  printf '%s\n' "$sgroups" | grep -qw 'audio' || fail "audio missing from SupplementaryGroups: $sgroups"
  systemctl show -p Environment --value resomatcha-studio.service | grep -Fq 'RESOMATCHA_PIPEDAL_INTEGRATION=1' \
    || fail "resomatcha-pipedal drop-in did not set RESOMATCHA_PIPEDAL_INTEGRATION=1"
  wait_studio_http 8085
  curl -fsS http://127.0.0.1:8085/api/meta | grep -Fq '"/var/pipedal/audio_uploads/ResoMatcha"' \
    || fail "Studio did not switch to /var/pipedal/audio_uploads/ResoMatcha after resomatcha-pipedal install"
  curl -fsS http://127.0.0.1:8085/api/meta | grep -Fq '"pipedal_integration":true' \
    || fail "integrated Studio /api/meta did not report pipedal_integration=true"
  st_int=$(curl -fsS http://127.0.0.1:8085/api/live/status)
  printf '%s' "$st_int" | grep -Fq '"pipedal_integration":true' \
    || fail "integrated Studio /api/live/status missing pipedal_integration=true: $st_int"
  printf '%s' "$st_int" | grep -Fq '"pipedal_state":"active"' \
    || fail "integrated Studio /api/live/status missing pipedal_state=active: $st_int"
  test -f /var/lib/resomatcha-studio/profiles/Source/keep-standalone.gtprofile \
    || fail "standalone profile was unexpectedly moved or deleted!"
  for sd in /var/pipedal/audio_uploads/ResoMatcha /var/pipedal/audio_uploads/ResoMatcha/Source /var/pipedal/audio_uploads/ResoMatcha/Target; do
    [[ "$(stat -c '%G %a' "$sd")" == "pipedal_d 2775" ]] || fail "wrong group/mode on $sd: $(stat -c '%G %a' "$sd")"
  done
  pass "resomatcha-pipedal installed: integration=1 (pipedal_state=active), drop-in, SupplementaryGroups, setgid 2775, sudoers 0440, standalone data preserved"

  # Cross-UID read/write verification (mockpipedal UID vs resomatcha UID via pipedal_d group + setgid)!
  su -s /bin/sh mockpipedal -c 'umask 0007; printf "GTP1 83 1 1\n1 2 3 4\n" > /var/pipedal/audio_uploads/ResoMatcha/Source/from-pipedal.gtprofile'
  curl -fsS http://127.0.0.1:8085/api/profiles | grep -Fq 'Source/from-pipedal.gtprofile' \
    || fail "Studio (resomatcha UID) could not read profile written by mockpipedal UID"
  cli_in=$(mktemp /tmp/resomatcha-cli-in.XXXXXXXX.gtprofile)
  printf 'GTP1 83 1 1\n1 2 3 4\n' > "$cli_in"
  chmod 0644 "$cli_in"
  sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library add "$cli_in" \
    /var/pipedal/audio_uploads/ResoMatcha --role Target --name "FromStudio" >/dev/null
  rm -f "$cli_in"
  shared_prof=$(find /var/pipedal/audio_uploads/ResoMatcha/Target -maxdepth 1 -name 'FromStudio*.gtprofile' | head -n 1)
  [[ -n "$shared_prof" && -f "$shared_prof" ]] || fail "resomatcha library add did not create shared profile under Target/"
  [[ "$(stat -c '%U:%G %a' "$shared_prof")" == "resomatcha:pipedal_d 660" ]] \
    || fail "unexpected owner/mode on shared profile: $(stat -c '%U:%G %a' "$shared_prof")"
  su -s /bin/sh mockpipedal -c "test -r '$shared_prof' && test -w '$shared_prof'" \
    || fail "mockpipedal UID cannot read/write shared 0660 profile created by resomatcha UID"
  pass "Cross-UID read/write and setgid 0660 sharing verified between resomatcha and mockpipedal"

  # Recording pause / paused.json protection across tools, studio, pipedal / recovery without deadlock!
  su -s /bin/sh resomatcha -c '/usr/libexec/resomatcha/resomatcha-audio-ctl stop'
  ! systemctl is-active --quiet pipedald.service || fail "audio-ctl stop did not stop mock pipedald"
  printf '{"pipedal_was_active":true,"reason":"test","pid":1,"ts":1}\n' > /var/lib/resomatcha-studio/paused.json
  chown resomatcha:resomatcha /var/lib/resomatcha-studio/paused.json
  chmod 0600 /var/lib/resomatcha-studio/paused.json

  if dpkg -r resomatcha-pipedal >/dev/null 2>&1; then fail "resomatcha-pipedal removal must be blocked during paused.json"; fi
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then fail "resomatcha-pipedal reinstall must be blocked during paused.json"; fi
  if dpkg -i "$TOOLS_DEB" >/dev/null 2>&1; then fail "resomatcha-tools reinstall must be blocked during paused.json"; fi
  if dpkg -i "$STUDIO_DEB" >/dev/null 2>&1; then fail "resomatcha-studio reinstall must be blocked during paused.json"; fi
  test -f /etc/sudoers.d/resomatcha-studio || fail "sudoers was unexpectedly lost during blocked removal!"
  pass "Pending paused.json protects pipedal, studio, tools, and sudoers permissions"

  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  sleep 1
  systemctl is-active --quiet pipedald.service || fail "Studio restart failed to recover pipedald"
  [[ ! -e /var/lib/resomatcha-studio/paused.json ]] || fail "paused.json was not cleared after recovery"
  pass "Mock PiPedal recording recovery on Studio restart verified (no deadlock)"

  # EnvironmentFile config parser edge cases across maintainer scripts:
  # indented quoted path with spaces + last-assignment-wins must block dpkg, and malformed quote must fail cleanly.
  cp -a /etc/resomatcha/studio.conf "$WORK/studio.conf.orig"
  restore_conf="$WORK/studio.conf.orig"
  custom_state="/var/lib/resomatcha-studio/custom paused.json"
  printf '{"pipedal_was_active":true}\n' > "$custom_state"
  chown resomatcha:resomatcha "$custom_state"
  chmod 0600 "$custom_state"
  {
    cat "$WORK/studio.conf.orig"
    printf '\n  RESOMATCHA_STATE_FILE="/var/lib/resomatcha-studio/ignored.json"\n'
    printf '  RESOMATCHA_STATE_FILE="%s"\n' "$custom_state"
  } > /etc/resomatcha/studio.conf
  if dpkg -r resomatcha-pipedal >/dev/null 2>&1; then
    cp -a "$WORK/studio.conf.orig" /etc/resomatcha/studio.conf
    rm -f "$custom_state"
    fail "indented/quoted RESOMATCHA_STATE_FILE with spaces failed to block resomatcha-pipedal removal"
  fi
  rm -f "$custom_state"
  printf 'RESOMATCHA_STATE_FILE="/unclosed\n' > /etc/resomatcha/studio.conf
  if dpkg -i "$TOOLS_DEB" >/dev/null 2>&1; then
    cp -a "$WORK/studio.conf.orig" /etc/resomatcha/studio.conf
    fail "malformed studio.conf quote was not rejected by preinst"
  fi
  cp -a "$WORK/studio.conf.orig" /etc/resomatcha/studio.conf
  restore_conf=''
  pass "Unified EnvironmentFile config parser verified for indented/quoted paths with spaces, duplicates, and syntax rejection"

  # Upgrade/reinstall stamp failures (RO write & commit mv) MUST preserve BOTH existing sudoers AND existing stamp!
  sudoers_sha_before=$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')
  stamp_sha_before=$(sha256sum /var/lib/resomatcha-pipedal/sudoers.sha256 | awk '{print $1}')

  # 4) Upgrade stamp write failure (read-only stamp dir)
  mount --bind /var/lib/resomatcha-pipedal /var/lib/resomatcha-pipedal
  mount -o remount,ro,bind /var/lib/resomatcha-pipedal
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    umount /var/lib/resomatcha-pipedal || true
    fail "resomatcha-pipedal upgrade must fail when stamp dir is read-only"
  fi
  umount /var/lib/resomatcha-pipedal
  [[ "$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')" == "$sudoers_sha_before" ]] \
    || fail "Upgrade stamp write failure altered existing sudoers!"
  [[ "$(sha256sum /var/lib/resomatcha-pipedal/sudoers.sha256 | awk '{print $1}')" == "$stamp_sha_before" ]] \
    || fail "Upgrade stamp write failure altered existing stamp!"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a

  # 5) Upgrade stamp commit (mv) failure -> MUST restore previous sudoers AND preserve previous stamp!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  if PATH="$WORK/fail-mv:$PATH" dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal upgrade must fail when stamp commit mv fails"
  fi
  [[ "$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')" == "$sudoers_sha_before" ]] \
    || fail "Upgrade stamp commit failure lost/altered existing sudoers!"
  [[ "$(stat -c '%U:%G %a' /etc/sudoers.d/resomatcha-studio)" == "root:root 440" ]] \
    || fail "Upgrade stamp commit failure altered sudoers owner/mode!"
  [[ "$(sha256sum /var/lib/resomatcha-pipedal/sudoers.sha256 | awk '{print $1}')" == "$stamp_sha_before" ]] \
    || fail "Upgrade stamp commit failure lost/altered existing stamp!"
  visudo -c >/dev/null || fail "visudo -c failed after upgrade stamp commit rollback"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  # 5b) Upgrade: SIGTERM between sudoers commit and stamp commit -> MUST restore previous sudoers & stamp with zero temp leaks!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  if PATH="$WORK/sigterm-visudo:$PATH" dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    fail "resomatcha-pipedal upgrade must fail when interrupted by SIGTERM mid-commit"
  fi
  [[ "$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')" == "$sudoers_sha_before" ]] \
    || fail "Upgrade mid-commit SIGTERM lost/altered existing sudoers!"
  [[ "$(stat -c '%U:%G %a' /etc/sudoers.d/resomatcha-studio)" == "root:root 440" ]] \
    || fail "Upgrade mid-commit SIGTERM altered sudoers owner/mode!"
  [[ "$(sha256sum /var/lib/resomatcha-pipedal/sudoers.sha256 | awk '{print $1}')" == "$stamp_sha_before" ]] \
    || fail "Upgrade mid-commit SIGTERM lost/altered existing stamp!"
  visudo -c >/dev/null || fail "visudo -c failed after upgrade SIGTERM rollback"
  check_no_sudoers_tmp
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  pass "Upgrade stamp failures (RO write, commit mv, mid-commit SIGTERM) preserved/restored sudoers & stamp with zero temp leaks"

  # Upgrade/reinstall failure MUST preserve existing valid /etc/sudoers.d/resomatcha-studio and recover via dpkg --configure -a!
  sudoers_sha_before=$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')
  mv /var/pipedal/audio_uploads/ResoMatcha/Target /var/pipedal/audio_uploads/ResoMatcha/Target.saved
  ln -s /tmp /var/pipedal/audio_uploads/ResoMatcha/Target
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    rm -f /var/pipedal/audio_uploads/ResoMatcha/Target
    mv /var/pipedal/audio_uploads/ResoMatcha/Target.saved /var/pipedal/audio_uploads/ResoMatcha/Target
    fail "resomatcha-pipedal upgrade/reinstall must fail when Target is a symlink"
  fi
  test -f /etc/sudoers.d/resomatcha-studio || fail "Upgrade failure deleted existing valid /etc/sudoers.d/resomatcha-studio!"
  [[ "$(sha256sum /etc/sudoers.d/resomatcha-studio | awk '{print $1}')" == "$sudoers_sha_before" ]] \
    || fail "Upgrade failure altered existing valid /etc/sudoers.d/resomatcha-studio!"
  [[ "$(stat -c '%U:%G %a' /etc/sudoers.d/resomatcha-studio)" == "root:root 440" ]] || fail "Upgrade failure altered sudoers mode"
  visudo -c >/dev/null || fail "visudo -c failed after failed upgrade"
  rm -f /var/pipedal/audio_uploads/ResoMatcha/Target
  mv /var/pipedal/audio_uploads/ResoMatcha/Target.saved /var/pipedal/audio_uploads/ResoMatcha/Target
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --configure -a
  pass "Upgrade failure preserved existing valid sudoers (0440, visudo OK) and recovered cleanly via dpkg --configure -a"

  # Malformed / shell-injection lines in /etc/resomatcha/studio.conf must NEVER be executed as shell!
  cp -p /etc/resomatcha/studio.conf "$WORK/studio.conf.saved"
  restore_conf="$WORK/studio.conf.saved"
  cat >> /etc/resomatcha/studio.conf <<'EOF'
RESOMATCHA_ALSA_DEVICE=$(touch /tmp/resomatcha-shell-exec-test)
MALFORMED LINE WITHOUT EQUALS
EOF
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -i --force-confold "$STUDIO_DEB"
  systemctl restart resomatcha-studio.service
  [[ ! -e /tmp/resomatcha-shell-exec-test ]] || fail "studio.conf shell metacharacters were executed!"
  cp -a "$WORK/studio.conf.saved" /etc/resomatcha/studio.conf
  restore_conf=''
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  pass "Malformed/shell-metacharacter studio.conf never executed as shell by maintainer scripts or systemd"

  # Explicit /etc/resomatcha/studio.conf override MUST beat 10-pipedal.conf default!
  restore_conf="$WORK/studio.conf.saved"
  sed -i 's/^RESOMATCHA_ALSA_DEVICE=.*/RESOMATCHA_ALSA_DEVICE=hw:TestCard/' /etc/resomatcha/studio.conf
  sed -i 's/^RESOMATCHA_STUDIO_PORT=.*/RESOMATCHA_STUDIO_PORT=8086/' /etc/resomatcha/studio.conf
  sed -i 's|^#RESOMATCHA_LIBRARY_DIR=.*|RESOMATCHA_LIBRARY_DIR=/var/lib/resomatcha-studio/profiles|' /etc/resomatcha/studio.conf
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  sleep 1
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"/var/lib/resomatcha-studio/profiles"' \
    || fail "explicit RESOMATCHA_LIBRARY_DIR in studio.conf did not override 10-pipedal.conf"
  # Restore commented RESOMATCHA_LIBRARY_DIR while keeping port 8086 & hw:TestCard
  sed -i 's|^RESOMATCHA_LIBRARY_DIR=.*|#RESOMATCHA_LIBRARY_DIR=/var/lib/resomatcha-studio/profiles|' /etc/resomatcha/studio.conf
  systemctl daemon-reload
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"/var/pipedal/audio_uploads/ResoMatcha"' \
    || fail "commented RESOMATCHA_LIBRARY_DIR did not fall back to PiPedal library"
  pass "/etc/resomatcha/studio.conf explicit precedence and fallback verified"

  # Admin RESOMATCHA_PIPEDAL_INTEGRATION=0 override in studio.conf beats 10-pipedal.conf and invokes helper 0 times.
  cp -a /etc/resomatcha/studio.conf "$WORK/studio.conf.port8086"
  restore_conf="$WORK/studio.conf.port8086"
  spy_dir=$(mktemp -d /tmp/resomatcha-verify-spy.XXXXXXXX)
  spy_ctl="$spy_dir/ctl"
  spy_log="$spy_dir/log"
  chgrp resomatcha "$spy_dir"
  chmod 0710 "$spy_dir"
  install -m 0620 -o root -g resomatcha /dev/null "$spy_log"
  cat > "$spy_ctl" <<EOF
#!/bin/sh
printf 'called:%s\\n' "\$*" >> "$spy_log" || exit 1
echo active
EOF
  chgrp resomatcha "$spy_ctl"
  chmod 0750 "$spy_ctl"
  runuser -u resomatcha -- "$spy_ctl" probe >/dev/null || fail "spy helper execution failed"
  grep -Fxq 'called:probe' "$spy_log" || fail "spy helper did not log probe"
  : > "$spy_log"
  printf '\nRESOMATCHA_PIPEDAL_INTEGRATION=0\nRESOMATCHA_AUDIO_CTL=%s\n' "$spy_ctl" >> /etc/resomatcha/studio.conf
  systemctl daemon-reload
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"pipedal_integration":false' \
    || fail "studio.conf RESOMATCHA_PIPEDAL_INTEGRATION=0 did not override 10-pipedal.conf"
  for _ in 1 2 3; do
    st_off=$(curl -fsS http://127.0.0.1:8086/api/live/status)
    printf '%s' "$st_off" | grep -Fq '"pipedal_state":"unavailable"' \
      || fail "disabled integration did not report pipedal_state=unavailable: $st_off"
  done
  sess_resp=$(curl -fsS -X POST -H 'Content-Type: application/json' -d '{"mode":"classic"}' http://127.0.0.1:8086/api/live/session/start)
  sess_id=$(printf '%s' "$sess_resp" | sed -n 's/.*"session_id":"\([^"]*\)".*/\1/p')
  [[ -n "$sess_id" ]] || fail "standalone session start failed when integration=0 in studio.conf: $sess_resp"
  curl -fsS -X POST -H "X-ResoMatcha-Session: ${sess_id}" -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:8086/api/live/session/cancel >/dev/null
  [[ -f "$spy_log" && ! -s "$spy_log" ]] || fail "audio helper was called despite RESOMATCHA_PIPEDAL_INTEGRATION=0!"
  cp -a "$WORK/studio.conf.port8086" /etc/resomatcha/studio.conf
  restore_conf=''
  systemctl daemon-reload
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/live/status | grep -Fq '"pipedal_state":"active"' \
    || fail "removing studio.conf RESOMATCHA_PIPEDAL_INTEGRATION=0 did not restore active state"
  pass "studio.conf RESOMATCHA_PIPEDAL_INTEGRATION=0 override precedence, zero helper calls, and daemon-reload restore verified"

  # Integration enabled (10-pipedal.conf) + non-executable or missing helper -> unknown + HTTP 503 (never falls back to standalone).
  ctl_path=/usr/libexec/resomatcha/resomatcha-audio-ctl
  [[ ! -e "$ctl_path.verifybak" && ! -L "$ctl_path.verifybak" ]] || fail "existing helper backup"
  restore_ctl=$ctl_path
  chmod 0644 "$restore_ctl"
  st_noexec=$(curl -fsS http://127.0.0.1:8086/api/live/status)
  printf '%s' "$st_noexec" | grep -Fq '"pipedal_integration":true' \
    || fail "non-executable helper fell back from integration=true: $st_noexec"
  printf '%s' "$st_noexec" | grep -Fq '"pipedal_state":"unknown"' \
    || fail "non-executable helper did not report pipedal_state=unknown: $st_noexec"
  http_noexec=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"mode":"classic"}' http://127.0.0.1:8086/api/live/session/start)
  [[ "$http_noexec" == "503" ]] || fail "non-executable helper returned HTTP $http_noexec instead of 503"

  mv /usr/libexec/resomatcha/resomatcha-audio-ctl /usr/libexec/resomatcha/resomatcha-audio-ctl.verifybak
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  wait_studio_http 8086
  st_missing=$(curl -fsS http://127.0.0.1:8086/api/live/status)
  printf '%s' "$st_missing" | grep -Fq '"pipedal_integration":true' \
    || fail "missing helper fell back to standalone mode: $st_missing"
  printf '%s' "$st_missing" | grep -Fq '"pipedal_state":"unknown"' \
    || fail "missing helper did not report pipedal_state=unknown: $st_missing"
  http_missing=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"mode":"classic"}' http://127.0.0.1:8086/api/live/session/start)
  [[ "$http_missing" == "503" ]] || fail "missing helper returned HTTP $http_missing instead of 503"

  mv /usr/libexec/resomatcha/resomatcha-audio-ctl.verifybak /usr/libexec/resomatcha/resomatcha-audio-ctl
  chmod 0755 /usr/libexec/resomatcha/resomatcha-audio-ctl
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  systemctl restart resomatcha-studio.service
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/live/status | grep -Fq '"pipedal_state":"active"' \
    || fail "restoring helper did not recover pipedal_state=active"
  restore_ctl=''
  pass "Integration enabled with non-executable/missing helper refuses standalone fallback (unknown + 503) and recovers on restore"

  # policy-rc.d (exit 101) compliance during package reinstall!
  pid_before=$(systemctl show -p MainPID --value resomatcha-studio.service)
  [[ ! -e /usr/sbin/policy-rc.d && ! -L /usr/sbin/policy-rc.d ]] || fail "existing policy-rc.d"
  remove_policy=1
  printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d
  chmod 0755 /usr/sbin/policy-rc.d
  dpkg -i --force-confold "$STUDIO_DEB"
  rm -f /usr/sbin/policy-rc.d
  remove_policy=0
  pid_after=$(systemctl show -p MainPID --value resomatcha-studio.service)
  [[ "$pid_before" == "$pid_after" ]] || fail "policy-rc.d (101) was not respected on reinstall (PID $pid_before -> $pid_after)"
  pass "policy-rc.d (exit 101) respected cleanly by deb-systemd-invoke"

  # Same-version reinstall of all 4 packages.
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -i --force-confold "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"
  grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:TestCard' /etc/resomatcha/studio.conf || fail "reinstall overwrote studio.conf"
  systemctl is-active --quiet resomatcha-studio.service || fail "reinstall left active service stopped"
  test -f /etc/sudoers.d/resomatcha-studio || fail "reinstall lost sudoers"
  pass "Same-version 4-package reinstall preserves admin config, sudoers, and active service"

  # Upgrade (with interrupted unpack -> dpkg --configure -a) & downgrade!
  if [[ -n "$UPGRADE_DIR" ]]; then
    UPG_LV2=$(find "$UPGRADE_DIR" -maxdepth 1 -name "resomatcha-lv2_*_${ARCH}.deb" | head -n 1)
    UPG_TOOLS=$(find "$UPGRADE_DIR" -maxdepth 1 -name "resomatcha-tools_*_${ARCH}.deb" | head -n 1)
    UPG_STUDIO=$(find "$UPGRADE_DIR" -maxdepth 1 -name "resomatcha-studio_*_${ARCH}.deb" | head -n 1)
    UPG_PIPEDAL=$(find "$UPGRADE_DIR" -maxdepth 1 -name "resomatcha-pipedal_*_${ARCH}.deb" | head -n 1)
    [[ -f "$UPG_LV2" && -f "$UPG_TOOLS" && -f "$UPG_STUDIO" && -f "$UPG_PIPEDAL" ]] || fail "missing 4 upgrade debs in $UPGRADE_DIR"

    systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
    dpkg --unpack --force-confold "$UPG_LV2" "$UPG_TOOLS" "$UPG_STUDIO" "$UPG_PIPEDAL"
    dpkg --configure -a --force-confold
    grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:TestCard' /etc/resomatcha/studio.conf || fail "upgrade overwrote studio.conf"
    systemctl is-active --quiet resomatcha-studio.service || fail "upgrade did not keep service active"
    test -f /etc/sudoers.d/resomatcha-studio || fail "upgrade lost sudoers"
    sleep 1
    curl -fsS http://127.0.0.1:8086/api/health >/dev/null || fail "upgraded Studio health check failed"
    pass "4-package revision upgrade + interrupted unpack recovery verified"

    systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
    dpkg -i --force-confold "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"
    grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:TestCard' /etc/resomatcha/studio.conf || fail "downgrade overwrote studio.conf"
    systemctl is-active --quiet resomatcha-studio.service || fail "downgrade did not keep service active"
    test -f /etc/sudoers.d/resomatcha-studio || fail "downgrade lost sudoers"
    pass "4-package downgrade verified"
  fi

  # Remove resomatcha-pipedal ALONE -> revokes sudoers immediately, drops SupplementaryGroups, integration=0, keeps profiles!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -r resomatcha-pipedal
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "sudoers remained after removing resomatcha-pipedal!"
  [[ ! -e /usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf ]] || fail "drop-in remained after removing resomatcha-pipedal"
  [[ ! -e /usr/libexec/resomatcha/resomatcha-audio-ctl ]] || fail "audio-ctl remained after removing resomatcha-pipedal"
  visudo -c >/dev/null || fail "visudo -c failed after removing resomatcha-pipedal"
  [[ -z "$(systemctl show -p SupplementaryGroups --value resomatcha-studio.service)" ]] \
    || fail "SupplementaryGroups remained after removing resomatcha-pipedal"
  systemctl show -p Environment --value resomatcha-studio.service | grep -Fq 'RESOMATCHA_PIPEDAL_INTEGRATION=0' \
    || fail "removing resomatcha-pipedal did not revert Environment to RESOMATCHA_PIPEDAL_INTEGRATION=0"
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"/var/lib/resomatcha-studio/profiles"' \
    || fail "Studio did not revert to standalone library after removing resomatcha-pipedal"
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"pipedal_integration":false' \
    || fail "Studio /api/meta did not report pipedal_integration=false after removing resomatcha-pipedal"
  curl -fsS http://127.0.0.1:8086/api/live/status | grep -Fq '"pipedal_state":"unavailable"' \
    || fail "Studio /api/live/status did not revert to unavailable after removing resomatcha-pipedal"
  test -f "$shared_prof" || fail "PiPedal shared profile was deleted on resomatcha-pipedal remove!"
  pass "resomatcha-pipedal removal reverts to integration=0 (unavailable), revokes sudoers & supplementary groups, preserves profiles"

  # Reinstall resomatcha-pipedal -> restores integration=1, sudoers, and drop-in cleanly!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -i "$PIPEDAL_DEB"
  test -f /etc/sudoers.d/resomatcha-studio || fail "sudoers not restored on resomatcha-pipedal reinstall"
  systemctl show -p Environment --value resomatcha-studio.service | grep -Fq 'RESOMATCHA_PIPEDAL_INTEGRATION=1' \
    || fail "reinstalling resomatcha-pipedal did not restore RESOMATCHA_PIPEDAL_INTEGRATION=1"
  wait_studio_http 8086
  curl -fsS http://127.0.0.1:8086/api/meta | grep -Fq '"pipedal_integration":true' \
    || fail "Studio /api/meta did not restore pipedal_integration=true after reinstalling resomatcha-pipedal"
  curl -fsS http://127.0.0.1:8086/api/live/status | grep -Fq '"pipedal_state":"active"' \
    || fail "Studio /api/live/status did not restore active after reinstalling resomatcha-pipedal"
  pass "resomatcha-pipedal reinstall restores integration=1 (active), sudoers, and drop-in"

  # Locally edited sudoers (even with '# Managed by resomatcha-pipedal' comment retained!)
  # MUST be preserved across reinstall/upgrade AND preserved (with warning) on remove!
  cp -p /etc/sudoers.d/resomatcha-studio "$WORK/sudoers.orig"
  printf '\n# Local admin comment\n' >> /etc/sudoers.d/resomatcha-studio
  chmod 0440 /etc/sudoers.d/resomatcha-studio
  visudo -cf /etc/sudoers.d/resomatcha-studio >/dev/null || fail "admin-edited sudoers syntax invalid"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -i "$PIPEDAL_DEB"
  grep -Fq '# Local admin comment' /etc/sudoers.d/resomatcha-studio \
    || fail "reinstall/upgrade overwrote locally edited sudoers!"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -r resomatcha-pipedal
  test -f /etc/sudoers.d/resomatcha-studio || fail "remove silently deleted locally edited sudoers!"
  grep -Fq '# Local admin comment' /etc/sudoers.d/resomatcha-studio \
    || fail "remove altered locally edited sudoers!"
  # Clean up admin custom file, purge state, and reinstall cleanly so unmodified remove test follows.
  rm -f /etc/sudoers.d/resomatcha-studio
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg --purge resomatcha-pipedal
  test ! -e /var/lib/resomatcha-pipedal/sudoers.sha256 || fail "purge left sudoers stamp behind"
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  dpkg -i "$PIPEDAL_DEB"
  test -f /etc/sudoers.d/resomatcha-studio || fail "reinstall after purge did not recreate sudoers"
  # Verify zero leaked temporary or backup sudoers files!
  if find /etc/sudoers.d /tmp -maxdepth 1 \( -name '.resomatcha-studio.tmp.*' -o -name 'resomatcha-sudoers-prev.*' \) | grep -q .; then
    fail "Leftover temporary/backup sudoers files detected!"
  fi
  pass "Admin-edited sudoers preserved on upgrade/remove, purge+reinstall clean, zero temp file leaks"

  # Remove all packages -> keeps studio.conf, user, state, standalone & shared profiles; revokes sudoers!
  dpkg -r resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "sudoers remained after remove"
  test -f /etc/resomatcha/studio.conf || fail "studio.conf lost on remove"
  grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:TestCard' /etc/resomatcha/studio.conf || fail "studio.conf edit lost on remove"
  test -f "$shared_prof" || fail "shared profile lost on remove"
  test -f /var/lib/resomatcha-studio/profiles/Source/keep-standalone.gtprofile || fail "standalone profile lost on remove"
  getent passwd resomatcha >/dev/null || fail "resomatcha user deleted on remove"
  pass "remove preserves admin config, account, state, and profiles; revokes sudoers"

  # Reinstall after remove preserves admin config.
  dpkg -i --force-confold "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"
  grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:TestCard' /etc/resomatcha/studio.conf || fail "reinstall after remove lost studio.conf"
  pass "reinstall after remove preserves admin config"

  # Purge all packages -> removes studio.conf, preserves account, state, and ALL profiles!
  dpkg --purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
  [[ ! -e /etc/resomatcha/studio.conf ]] || fail "conffile remained after purge"
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "sudoers remained after purge"
  test -f "$shared_prof" || fail "shared profile deleted on purge!"
  test -f /var/lib/resomatcha-studio/profiles/Source/keep-standalone.gtprofile || fail "standalone profile deleted on purge!"
  test -d /var/lib/resomatcha-studio || fail "state dir deleted on purge!"
  getent passwd resomatcha >/dev/null || fail "resomatcha user deleted on purge!"
  pass "purge removes conffile & sudoers while preserving account, state, and all profiles"

  # Clean reinstall after purge + systemctl enable --now / disable --now!
  systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
  apt-get install -y --no-install-recommends "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"
  ! systemctl is-enabled --quiet resomatcha-studio.service 2>/dev/null || fail "reinstall after purge auto-enabled service"
  ! systemctl is-active --quiet resomatcha-studio.service 2>/dev/null || fail "reinstall after purge auto-started service"
  systemctl enable --now resomatcha-studio.service
  wait_studio_http 8085
  systemctl disable --now resomatcha-studio.service
  ! systemctl is-active --quiet resomatcha-studio.service || fail "systemctl disable --now did not stop service"
  ! systemctl is-enabled --quiet resomatcha-studio.service || fail "systemctl disable --now did not disable service"
  pass "reinstall after purge and systemctl enable/disable verified"

  # Optional previous same-version (e.g. Phase 5.9.3 1.0.0-1 -> current 1.0.0-1) reinstall test!
  if [[ -n "$PREVIOUS_DEB_DIR" ]]; then
    PREV_LV2="$PREVIOUS_DEB_DIR/resomatcha-lv2_${DEB_VER}_${ARCH}.deb"
    PREV_TOOLS="$PREVIOUS_DEB_DIR/resomatcha-tools_${DEB_VER}_${ARCH}.deb"
    PREV_STUDIO="$PREVIOUS_DEB_DIR/resomatcha-studio_${DEB_VER}_${ARCH}.deb"
    PREV_PIPEDAL="$PREVIOUS_DEB_DIR/resomatcha-pipedal_${DEB_VER}_${ARCH}.deb"
    for pf in "$PREV_LV2" "$PREV_TOOLS" "$PREV_STUDIO" "$PREV_PIPEDAL"; do
      [[ -f "$pf" ]] || fail "missing previous same-version deb: $pf"
    done
    dpkg --purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
    systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
    dpkg -i "$PREV_LV2" "$PREV_TOOLS" "$PREV_STUDIO" "$PREV_PIPEDAL"
    sed -i 's/^RESOMATCHA_ALSA_DEVICE=.*/RESOMATCHA_ALSA_DEVICE=hw:Stomp/' /etc/resomatcha/studio.conf
    systemctl enable --now resomatcha-studio.service
    wait_studio_http 8085
    # Reinstall current same-version packages over previous 1.0.0-1 preserving admin studio.conf.
    systemctl reset-failed resomatcha-studio.service 2>/dev/null || true
    dpkg -i --force-confold "$LV2_DEB" "$TOOLS_DEB" "$STUDIO_DEB" "$PIPEDAL_DEB"
    systemctl daemon-reload
    wait_studio_http 8085
    grep -qx 'RESOMATCHA_ALSA_DEVICE=hw:Stomp' /etc/resomatcha/studio.conf \
      || fail "same-version reinstall from previous 1.0.0-1 overwrote studio.conf"
    systemctl show -p Environment --value resomatcha-studio.service | grep -Fq 'RESOMATCHA_PIPEDAL_INTEGRATION=1' \
      || fail "same-version reinstall from previous 1.0.0-1 did not apply RESOMATCHA_PIPEDAL_INTEGRATION=1"
    curl -fsS http://127.0.0.1:8085/api/live/status | grep -Fq '"pipedal_state":"active"' \
      || fail "same-version reinstall from previous 1.0.0-1 did not report pipedal_state=active"
    test -f "$shared_prof" || fail "same-version reinstall from previous 1.0.0-1 lost shared profile"
    test -f /etc/sudoers.d/resomatcha-studio && visudo -c >/dev/null || fail "sudoers check failed after previous 1.0.0-1 reinstall"
    systemctl disable --now resomatcha-studio.service
    pass "Same-version reinstall from previous ${DEB_VER} (${PREVIOUS_DEB_DIR}) verified with config, profiles, integration=1, and sudoers preserved"
  fi

  # Clean up mock pipedald unit.
  systemctl stop pipedald.service || true
  rm -f /etc/systemd/system/pipedald.service
  systemctl daemon-reload
  print_scope_summary \
    "full-systemd-vm" \
    "NOT_APPLICABLE (superseded by full systemd VM lifecycle)" \
    "EXECUTED_PASS"
else
  # Non-systemd container/chroot path: verify resomatcha-pipedal mid-install safety, tmpfiles fallback, and sudoers add/remove.
  getent group pipedal_d >/dev/null || groupadd --system pipedal_d
  getent group audio >/dev/null || groupadd --system audio
  mkdir -p /var/pipedal/audio_uploads/ResoMatcha
  chgrp pipedal_d /var/pipedal/audio_uploads /var/pipedal/audio_uploads/ResoMatcha
  chmod 0755 /var/pipedal/audio_uploads
  # Mid-install failure check in container as well: symlink prevents sudoers creation.
  apt-get install -y --no-install-recommends sudo alsa-utils >/dev/null
  had_csrc_dir=0
  if [[ -d /var/pipedal/audio_uploads/ResoMatcha/Source && ! -L /var/pipedal/audio_uploads/ResoMatcha/Source ]]; then
    mv /var/pipedal/audio_uploads/ResoMatcha/Source /var/pipedal/audio_uploads/ResoMatcha/Source.pretest
    had_csrc_dir=1
  fi
  ln -sfn /tmp /var/pipedal/audio_uploads/ResoMatcha/Source
  if dpkg -i "$PIPEDAL_DEB" >/dev/null 2>&1; then
    rm -f /var/pipedal/audio_uploads/ResoMatcha/Source
    [[ "$had_csrc_dir" -eq 1 ]] && mv /var/pipedal/audio_uploads/ResoMatcha/Source.pretest /var/pipedal/audio_uploads/ResoMatcha/Source
    fail "container: resomatcha-pipedal fresh install must fail on symlink Source"
  fi
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "container: failed fresh install left sudoers behind"
  rm -f /var/pipedal/audio_uploads/ResoMatcha/Source
  if [[ "$had_csrc_dir" -eq 1 ]]; then
    mv /var/pipedal/audio_uploads/ResoMatcha/Source.pretest /var/pipedal/audio_uploads/ResoMatcha/Source
  fi
  dpkg --configure -a
  test -f /etc/sudoers.d/resomatcha-studio || fail "container: sudoers missing after dpkg --configure -a"
  [[ "$(stat -c '%U:%G %a' /etc/sudoers.d/resomatcha-studio)" == "root:root 440" ]] || fail "container: wrong sudoers mode"
  visudo -c >/dev/null || fail "container: visudo -c failed"
  [[ "$(stat -c '%G %a' /var/pipedal/audio_uploads/ResoMatcha)" == "pipedal_d 2775" ]] || fail "container: wrong shared dir mode"
  dpkg -r resomatcha-pipedal
  [[ ! -e /etc/sudoers.d/resomatcha-studio ]] || fail "container: sudoers remained after resomatcha-pipedal remove"
  dpkg --purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
  pass "Non-systemd container/chroot lifecycle for all 4 packages verified"
  print_scope_summary \
    "container-no-systemd" \
    "EXECUTED_PASS" \
    "SKIPPED (no active systemd PID 1; run with --full-lifecycle on a systemd VM)"
fi

echo "DEBIAN PACKAGE VERIFICATION COMPLETE"
