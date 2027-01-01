# Shared POSIX sh parser for /etc/resomatcha/studio.conf (systemd EnvironmentFile subset).
# Used directly by deploy/studio-service.sh and embedded at build time into Debian
# maintainer scripts via debian/rules (override_dh_installdeb) so packaged scripts
# remain completely standalone. Never executes config values as shell code.
parse_studio_conf_var() {
	pkg="$1"
	key="$2"
	mark_found="${3:-}"
	conf="/etc/resomatcha/studio.conf"
	conf_dir=$(dirname "$conf")
	if [ -L "$conf_dir" ]; then
		echo "$pkg: refusing symlink config directory: $conf_dir" >&2
		return 1
	fi
	if [ -e "$conf_dir" ]; then
		if [ ! -d "$conf_dir" ]; then
			echo "$pkg: invalid config directory (not a directory): $conf_dir" >&2
			return 1
		fi
		if [ ! -x "$conf_dir" ]; then
			echo "$pkg: cannot access config directory (permission denied): $conf_dir" >&2
			return 1
		fi
	else
		conf_parent=$(dirname "$conf_dir")
		if [ -d "$conf_parent" ] && [ ! -x "$conf_parent" ]; then
			echo "$pkg: cannot access parent of config directory (permission denied): $conf_parent" >&2
			return 1
		fi
		return 0
	fi
	if [ -L "$conf" ]; then
		echo "$pkg: refusing symlink config: $conf" >&2
		return 1
	fi
	if [ ! -e "$conf" ]; then
		return 0
	fi
	if [ ! -f "$conf" ]; then
		echo "$pkg: invalid config file (not a regular file): $conf" >&2
		return 1
	fi
	if [ ! -r "$conf" ]; then
		echo "$pkg: cannot read config file (permission denied): $conf" >&2
		return 1
	fi
	awk -v target="$key" -v pkg="$pkg" -v conf="$conf" -v marked="$mark_found" '
		BEGIN { found = 0; val = ""; failed = 0; prev_cont = 0 }
		{
			line = $0
			sub(/\r$/, "", line)
			sub(/^[ \t]+/, "", line)
			if (prev_cont) {
				if (line == target || line ~ ("^" target "([ \t]*=|[ \t])")) {
					printf "%s: ambiguous line continuation before %s in %s:%d\n", pkg, target, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				prev_cont = (line ~ /\\$/) ? 1 : 0
				next
			}
			if (line == "" || line ~ /^[#;]/) next
			eq = index(line, "=")
			if (eq <= 1) {
				if (line == target || line ~ ("^" target "[ \t]")) {
					printf "%s: invalid syntax for %s in %s:%d\n", pkg, target, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				prev_cont = (line ~ /\\$/) ? 1 : 0
				next
			}
			k = substr(line, 1, eq - 1)
			k_trim = k
			sub(/[ \t]+$/, "", k_trim)
			if (k != target) {
				if (k_trim == target) {
					printf "%s: invalid key syntax for %s in %s:%d\n", pkg, target, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				prev_cont = (line ~ /\\$/) ? 1 : 0
				next
			}
			if (line ~ /\\$/) {
				printf "%s: unsupported line continuation for %s in %s:%d\n", pkg, target, conf, NR > "/dev/stderr"
				failed = 1; exit 2
			}
			raw = substr(line, eq + 1)
			sub(/^[ \t]+/, "", raw)
			sub(/[ \t]+$/, "", raw)
			q = substr(raw, 1, 1)
			parsed = ""
			if (q == "\047") {
				n = length(raw)
				if (n < 2 || substr(raw, n, 1) != "\047") {
					printf "%s: unclosed or invalid single quote in %s:%d\n", pkg, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				inner = substr(raw, 2, n - 2)
				if (index(inner, "\047") > 0) {
					printf "%s: unexpected single quote in %s:%d\n", pkg, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				parsed = inner
			} else if (q == "\"") {
				n = length(raw)
				if (n < 2) {
					printf "%s: unclosed double quote in %s:%d\n", pkg, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				closed = 0
				i = 2
				while (i <= n) {
					ch = substr(raw, i, 1)
					if (ch == "\\") {
						if (i == n) {
							printf "%s: dangling escape in %s:%d\n", pkg, conf, NR > "/dev/stderr"
							failed = 1; exit 2
						}
						nx = substr(raw, i + 1, 1)
						if (nx == "\"" || nx == "\\") {
							parsed = parsed nx
						} else {
							printf "%s: unsupported escape in %s:%d\n", pkg, conf, NR > "/dev/stderr"
							failed = 1; exit 2
						}
						i += 2
						continue
					}
					if (ch == "\"") {
						if (i != n) {
							printf "%s: trailing characters after closing quote in %s:%d\n", pkg, conf, NR > "/dev/stderr"
							failed = 1; exit 2
						}
						closed = 1
						break
					}
					parsed = parsed ch
					i++
				}
				if (!closed) {
					printf "%s: unclosed double quote in %s:%d\n", pkg, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
			} else {
				if (raw ~ /["\047\\]/) {
					printf "%s: ambiguous quote or escape in unquoted value in %s:%d\n", pkg, conf, NR > "/dev/stderr"
					failed = 1; exit 2
				}
				parsed = raw
			}
			if (k == target) {
				found = 1
				val = parsed
			}
		}
		END {
			if (failed) exit 2
			if (found) {
				if (marked == "--marked") printf "SET:%s\n", val
				else printf "%s\n", val
			}
		}
	' "$conf" || return 1
}

# Resolve RESOMATCHA_STATE_FILE consistently across manual deploy scripts and
# Debian maintainer scripts using the standard Studio systemd WorkingDirectory.
resolve_studio_state_file() {
	pkg="$1"
	raw_marked=$(parse_studio_conf_var "$pkg" "RESOMATCHA_STATE_FILE" "--marked") || return 1
	if [ -z "$raw_marked" ]; then
		printf '%s\n' "/var/lib/resomatcha-studio/paused.json"
		return 0
	fi
	case "$raw_marked" in
		SET:*) val=${raw_marked#SET:} ;;
		*)
			echo "$pkg: internal error resolving RESOMATCHA_STATE_FILE" >&2
			return 1
			;;
	esac
	if [ -z "$val" ]; then
		echo "$pkg: explicit empty RESOMATCHA_STATE_FILE in /etc/resomatcha/studio.conf is ambiguous; unset it or set an explicit path" >&2
		return 1
	fi
	trimmed_ws=$(printf '%s' "$val" | tr -d ' \t\r')
	if [ -z "$trimmed_ws" ]; then
		echo "$pkg: invalid whitespace-only RESOMATCHA_STATE_FILE in /etc/resomatcha/studio.conf" >&2
		return 1
	fi
	case "$val" in
		" "*|*" "|"	"*|*"	")
			echo "$pkg: invalid leading or trailing whitespace in RESOMATCHA_STATE_FILE: '$val'" >&2
			return 1
			;;
		.|..|../*|*/../*|*/..|*/|*/.)
			echo "$pkg: invalid RESOMATCHA_STATE_FILE (directory or '..' traversal): $val" >&2
			return 1
			;;
		/*)
			printf '%s\n' "$val"
			;;
		*)
			printf '%s\n' "/var/lib/resomatcha-studio/$val"
			;;
	esac
}
