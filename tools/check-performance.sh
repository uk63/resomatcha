#!/usr/bin/env bash
# Build and collect synthetic qualification evidence only. No privileged operations.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $(uname -s) != Linux || ! $(uname -m) =~ ^(aarch64|x86_64)$ || $(getconf LONG_BIT) != 64 ]]; then
  echo "Requires Linux arm64 or x86_64 with 64-bit userspace." >&2
  exit 2
fi
out=$(mktemp -d "$PWD/performance-results-XXXXXXXX")
finish() {
  local code=$?
  trap - EXIT
  echo "$code" > "$out/exit-code"
  tar -czf "$out.tar.gz" --exclude=build -C "$out" .
  echo "Evidence: $out.tar.gz (exit $code)"
  exit "$code"
}
trap finish EXIT
snapshot() {
  date -u
  uname -rm
  for f in /sys/class/thermal/thermal_zone0/temp /sys/devices/system/cpu/cpu0/cpufreq/scaling_{governor,cur_freq}; do
    if [[ -r $f ]]; then echo "$f $(cat "$f")"; fi
  done
  if command -v vcgencmd >/dev/null; then vcgencmd get_throttled || true; fi
}
snapshot > "$out/before.txt"
cmake -S . -B "$out/build" -DCMAKE_BUILD_TYPE=Release -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_FULL_VALIDATION=ON 2>&1 | tee "$out/configure.log"
cmake --build "$out/build" -j2 2>&1 | tee "$out/build.log"
snapshot > "$out/pre-test.txt"
rc=0
python3 tools/qualify.py --build "$out/build" --output "$out/qualification" --jobs 2 2>&1 | tee "$out/qualify.log" || rc=$?
snapshot > "$out/after.txt"
exit "$rc"
