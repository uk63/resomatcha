package main

import (
	"fmt"
	"strings"

	"github.com/uk63/resomatcha/internal/dsp"
)

func generateCompletion(shell string, root *CommandSpec) (string, error) {
	switch shell {
	case "bash":
		return generateBashCompletion(root), nil
	case "zsh":
		return generateZshCompletion(root), nil
	case "fish":
		return generateFishCompletion(root), nil
	default:
		return "", fmt.Errorf("unsupported shell %q (expected bash, zsh, or fish)", shell)
	}
}

func joinEnumValues(enums []dsp.EnumItem) string {
	vals := make([]string, len(enums))
	for i, e := range enums {
		vals[i] = e.Value
	}
	return strings.Join(vals, " ")
}

func optionWords(spec *CommandSpec) string {
	words := []string{"-h", "--help"}
	for _, o := range spec.Options {
		if o.Short != "" {
			words = append(words, "-"+o.Short)
		}
		words = append(words, "--"+o.Name)
	}
	return strings.Join(words, " ")
}

func walkLeafCommands(c *CommandSpec, prefix string, fn func(cmdKey string, leaf *CommandSpec)) {
	if len(c.Subcommands) > 0 {
		for _, sub := range c.Subcommands {
			next := sub.Name
			if prefix != "" {
				next = prefix + ":" + sub.Name
			}
			walkLeafCommands(sub, next, fn)
		}
		return
	}
	if prefix != "" {
		fn(prefix, c)
	}
}

func fileKindToken(fk FileKind) string {
	switch fk {
	case FileDir:
		return "dir"
	case FileProfile:
		return "profile"
	case FileWAV:
		return "wav"
	case FileZIP:
		return "zip"
	case FileOutWAV, FileOutProfile, FileOutZIP, FileAny:
		return "any"
	default:
		return "none"
	}
}

// generateBashCompletion emits a self-contained static Bash completion script.
// Uses only Bash builtins and compgen; never executes external commands or eval.
func generateBashCompletion(root *CommandSpec) string {
	var b strings.Builder
	parentPattern := strings.Join(root.parentSubcommandNames(), "|")

	b.WriteString(`# Bash completion for resomatcha (generated statically; no side effects).
_resomatcha_complete_files() {
  local cur="$1" kind="$2" prefix="${3:-}"
  local quote="" raw="$cur" item lower out_prefix="$prefix"
  local -a matches=()
  if [[ "$raw" == \"* ]]; then
    quote='"'
    raw="${raw#\"}"
  elif [[ "$raw" == \'* ]]; then
    quote="'"
    raw="${raw#\'}"
  elif [[ "$raw" == *\\* ]]; then
    # Unescape common backslash-escaped path characters before compgen lookup.
    raw="${raw//\\ / }"
    raw="${raw//\\(/\(}"
    raw="${raw//\\)/\)}"
    raw="${raw//\\\'/\'}"
    raw="${raw//\\\"/\"}"
  fi
  # With compopt -o filenames, Bash readline preserves the user's opening quote and
  # appends the closing quote automatically when COMPREPLY holds the unquoted filename.
  # Only preserve the quote manually when it follows an inline prefix (e.g. --output="...).
  if [[ -n "$prefix" && -n "$quote" ]]; then
    out_prefix="${prefix}${quote}"
  fi
  compopt -o filenames 2>/dev/null || true
  if [[ "$kind" == "dir" ]]; then
    while IFS= read -r item; do
      matches+=("${out_prefix}${item}")
    done < <(compgen -d -- "$raw")
    COMPREPLY=("${matches[@]}")
    return
  fi
  if [[ "$kind" == "any" ]]; then
    while IFS= read -r item; do
      matches+=("${out_prefix}${item}")
    done < <(compgen -f -- "$raw")
    COMPREPLY=("${matches[@]}")
    return
  fi
  while IFS= read -r item; do
    if [[ -d "$item" ]]; then
      matches+=("${out_prefix}${item}")
      continue
    fi
    lower="${item,,}"
    case "$kind" in
      profile) [[ "$lower" == *.gtprofile || "$lower" == *.txt ]] && matches+=("${out_prefix}${item}") ;;
      wav)     [[ "$lower" == *.wav ]] && matches+=("${out_prefix}${item}") ;;
      zip)     [[ "$lower" == *.zip ]] && matches+=("${out_prefix}${item}") ;;
    esac
  done < <(compgen -f -- "$raw")
  COMPREPLY=("${matches[@]}")
}

_resomatcha_complete_words() {
  local cur="$1" words="$2" prefix="${3:-}"
  local item
  local -a matches=()
  while IFS= read -r item; do
    matches+=("${prefix}${item}")
  done < <(compgen -W "$words" -- "$cur")
  COMPREPLY=("${matches[@]}")
}

_resomatcha_complete_options() {
  local cur="$1" words="$2" used="$3"
  local item filtered=""
  for item in $words; do
    if [[ "$used" != *"|${item}|"* ]]; then
      filtered+=" ${item}"
    fi
  done
  _resomatcha_complete_words "$cur" "${filtered# }"
}

_resomatcha_option_aliases() {
  local cmd="$1" opt="$2"
  case "$cmd:$opt" in
    *:-h|*:--help) printf '%s' '-h|--help' ;;
`)
	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		for _, o := range leaf.Options {
			if o.Short != "" {
				fmt.Fprintf(&b, "    %s:-%s|%s:--%s) printf '%%s' '-%s|--%s' ;;\n",
					cmdKey, o.Short, cmdKey, o.Name, o.Short, o.Name)
			}
		}
	})
	b.WriteString(`    *) printf '%s' "$opt" ;;
  esac
}

_resomatcha_takes_value() {
  local cmd="$1" opt="$2"
  case "$cmd:$opt" in
`)
	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		for _, o := range leaf.Options {
			if o.Bool {
				continue
			}
			if o.Short != "" {
				fmt.Fprintf(&b, "    %s:-%s|%s:--%s) return 0 ;;\n", cmdKey, o.Short, cmdKey, o.Name)
			} else {
				fmt.Fprintf(&b, "    %s:--%s) return 0 ;;\n", cmdKey, o.Name)
			}
		}
	})

	b.WriteString(`  esac
  return 1
}

_resomatcha_completions() {
  local cur="${COMP_WORDS[COMP_CWORD]}"
  local i=1 cmd1="" cmd2="" end_opts=0 need_val="" pos_count=0 tok used_opts="|" opt_key aliases
  COMPREPLY=()

  while (( i < COMP_CWORD )); do
    tok="${COMP_WORDS[i]}"
    if (( end_opts )); then
      pos_count=$((pos_count + 1))
      i=$((i + 1))
      continue
    fi
    if [[ "$tok" == "--" ]]; then
      end_opts=1
      i=$((i + 1))
      continue
    fi
    if [[ -n "$need_val" ]]; then
      if [[ "$tok" == "=" ]]; then
        i=$((i + 1))
        continue
      fi
      need_val=""
      i=$((i + 1))
      continue
    fi
    if [[ -z "$cmd1" ]]; then
      if [[ "$tok" != -* ]]; then
        cmd1="$tok"
      fi
      i=$((i + 1))
      continue
    fi
    if [[ -z "$cmd2" ]]; then
      case "$cmd1" in
`)
	fmt.Fprintf(&b, "        %s)\n", parentPattern)
	b.WriteString(`          if [[ "$tok" != -* ]]; then
            cmd2="$tok"
            i=$((i + 1))
            continue
          fi
          ;;
      esac
    fi
    local active_cmd="$cmd1"
    if [[ -n "$cmd2" ]]; then active_cmd="${cmd1}:${cmd2}"; fi
    if [[ "$tok" == --*=* || "$tok" == -?=* ]]; then
      opt_key="${tok%%=*}"
      aliases=$(_resomatcha_option_aliases "$active_cmd" "$opt_key")
      used_opts+="${aliases}|"
      i=$((i + 1))
      continue
    fi
    if [[ "$tok" == -* ]]; then
      aliases=$(_resomatcha_option_aliases "$active_cmd" "$tok")
      used_opts+="${aliases}|"
      if _resomatcha_takes_value "$active_cmd" "$tok"; then
        need_val="$tok"
      fi
      i=$((i + 1))
      continue
    fi
    pos_count=$((pos_count + 1))
    i=$((i + 1))
  done

  if [[ -z "$cmd1" ]]; then
    if [[ "$cur" == -* ]]; then
      _resomatcha_complete_words "$cur" "-h --help --version"
    else
`)
	topNames := make([]string, len(root.Subcommands))
	for i, s := range root.Subcommands {
		topNames[i] = s.Name
	}
	fmt.Fprintf(&b, "      _resomatcha_complete_words \"$cur\" %q\n", strings.Join(topNames, " "))
	b.WriteString(`    fi
    return
  fi

  if [[ -z "$cmd2" ]]; then
    case "$cmd1" in
`)
	for _, sub := range root.Subcommands {
		if len(sub.Subcommands) == 0 {
			continue
		}
		names := make([]string, len(sub.Subcommands))
		for i, ss := range sub.Subcommands {
			names[i] = ss.Name
		}
		fmt.Fprintf(&b, "      %s)\n", sub.Name)
		b.WriteString("        if [[ \"$cur\" == -* ]]; then\n")
		b.WriteString("          _resomatcha_complete_words \"$cur\" \"-h --help\"\n")
		b.WriteString("        else\n")
		fmt.Fprintf(&b, "          _resomatcha_complete_words \"$cur\" %q\n", strings.Join(names, " "))
		b.WriteString("        fi\n        return ;;\n")
	}
	b.WriteString(`    esac
  fi

  local active_cmd="$cmd1"
  if [[ -n "$cmd2" ]]; then active_cmd="${cmd1}:${cmd2}"; fi

  local opt_name="$need_val" val_cur="$cur" val_prefix=""
  if (( ! end_opts )) && [[ -z "$opt_name" && ( "$cur" == --*=* || "$cur" == -?=* ) ]]; then
    opt_name="${cur%%=*}"
    val_cur="${cur#*=}"
    val_prefix="${opt_name}="
  elif [[ -n "$opt_name" && "$cur" == "=" ]]; then
    val_cur=""
    val_prefix="="
  fi

  if [[ -n "$opt_name" ]]; then
    case "$active_cmd:$opt_name" in
`)
	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		for _, o := range leaf.Options {
			if o.Bool {
				continue
			}
			pat := fmt.Sprintf("%s:--%s", cmdKey, o.Name)
			if o.Short != "" {
				pat = fmt.Sprintf("%s:-%s|%s:--%s", cmdKey, o.Short, cmdKey, o.Name)
			}
			if len(o.Enums) > 0 {
				fmt.Fprintf(&b, "      %s) _resomatcha_complete_words \"$val_cur\" %q \"$val_prefix\"; return ;;\n", pat, joinEnumValues(o.Enums))
			} else if o.FileKind != FileNone {
				fmt.Fprintf(&b, "      %s) _resomatcha_complete_files \"$val_cur\" %q \"$val_prefix\"; return ;;\n", pat, fileKindToken(o.FileKind))
			}
		}
	})

	b.WriteString(`    esac
    return
  fi

  if (( ! end_opts )) && [[ "$cur" == -* ]]; then
    case "$active_cmd" in
`)
	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		fmt.Fprintf(&b, "      %s) _resomatcha_complete_options \"$cur\" %q \"$used_opts\"; return ;;\n", cmdKey, optionWords(leaf))
	})

	b.WriteString(`    esac
    return
  fi

  case "$active_cmd" in
`)
	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		if len(leaf.Positionals) == 0 {
			return
		}
		firstKind := leaf.Positionals[0].FileKind
		same := true
		for _, p := range leaf.Positionals[1:] {
			if p.FileKind != firstKind {
				same = false
				break
			}
		}
		if same {
			fmt.Fprintf(&b, "    %s) _resomatcha_complete_files \"$cur\" %q; return ;;\n", cmdKey, fileKindToken(firstKind))
			return
		}
		fmt.Fprintf(&b, "    %s)\n      case \"$pos_count\" in\n", cmdKey)
		for idx, p := range leaf.Positionals {
			if p.Variadic {
				fmt.Fprintf(&b, "        *) _resomatcha_complete_files \"$cur\" %q ;;\n", fileKindToken(p.FileKind))
			} else {
				fmt.Fprintf(&b, "        %d) _resomatcha_complete_files \"$cur\" %q ;;\n", idx, fileKindToken(p.FileKind))
			}
		}
		b.WriteString("      esac\n      return ;;\n")
	})

	b.WriteString(`  esac
}

complete -F _resomatcha_completions resomatcha
`)
	return b.String()
}

func zshEscapeSingle(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}

func zshEscapeBracket(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `'\''`, `[`, `\[`, `]`, `\]`, `:`, `\:`).Replace(s)
}

func zshDescribeItem(val, desc string) string {
	cleanDesc := strings.NewReplacer(`\`, `\\`, `'`, `'\''`).Replace(desc)
	return fmt.Sprintf("'%s:%s'", zshEscapeSingle(val), cleanDesc)
}

func zshFileAction(fk FileKind) string {
	switch fk {
	case FileDir:
		return "_files -/"
	case FileProfile:
		return `_files -g "*.gtprofile *.GTPROFILE *.txt *.TXT"`
	case FileWAV:
		return `_files -g "*.wav *.WAV"`
	case FileZIP:
		return `_files -g "*.zip *.ZIP"`
	case FileOutWAV, FileOutProfile, FileOutZIP, FileAny:
		return "_files"
	default:
		return " "
	}
}

func zshFuncName(parts ...string) string {
	joined := strings.Join(parts, "_")
	return "_resomatcha_" + strings.ReplaceAll(joined, "-", "_")
}

type zshEnumHelper struct {
	funcName string
	label    string
	items    []dsp.EnumItem
}

func enumItemsEqual(a, b []dsp.EnumItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// collectZshEnumHelpers derives every Zsh _describe helper automatically from OptionSpec.Enums.
func collectZshEnumHelpers(root *CommandSpec) ([]zshEnumHelper, map[string]string) {
	var helpers []zshEnumHelper
	byKey := make(map[string]zshEnumHelper)
	optToFunc := make(map[string]string)

	walkLeafCommands(root, "", func(cmdKey string, leaf *CommandSpec) {
		for _, o := range leaf.Options {
			if len(o.Enums) == 0 {
				continue
			}
			base := zshFuncName("enum", o.Name)
			fn := base
			if existing, ok := byKey[base]; ok && !enumItemsEqual(existing.items, o.Enums) {
				fn = zshFuncName("enum", strings.ReplaceAll(cmdKey, ":", "_"), o.Name)
			}
			if _, exists := byKey[fn]; !exists {
				lbl := o.EnumLabel
				if lbl == "" {
					lbl = o.Name
				}
				h := zshEnumHelper{funcName: fn, label: lbl, items: o.Enums}
				byKey[fn] = h
				helpers = append(helpers, h)
			}
			optToFunc[cmdKey+":"+o.Name] = fn
		}
	})
	return helpers, optToFunc
}

// generateZshCompletion emits a static Zsh completion script compatible with
// /usr/share/zsh/vendor-completions/_resomatcha and direct sourcing.
func generateZshCompletion(root *CommandSpec) string {
	var b strings.Builder
	b.WriteString("#compdef resomatcha\n")
	b.WriteString("# Zsh completion for resomatcha (generated statically; no side effects).\n\n")

	// Derive shared _describe helpers directly from CommandSpec/OptionSpec.
	enumHelpers, optEnumFunc := collectZshEnumHelpers(root)
	for _, h := range enumHelpers {
		fmt.Fprintf(&b, "%s() {\n  local -a items\n  items=(\n", h.funcName)
		for _, it := range h.items {
			fmt.Fprintf(&b, "    %s\n", zshDescribeItem(it.Value, it.Desc))
		}
		fmt.Fprintf(&b, "  )\n  _describe -t values '%s' items\n}\n\n", zshEscapeSingle(h.label))
	}

	var emitLeaf func(path []string, c *CommandSpec)
	emitLeaf = func(path []string, c *CommandSpec) {
		if len(c.Subcommands) > 0 {
			for _, sub := range c.Subcommands {
				emitLeaf(append(append([]string{}, path...), sub.Name), sub)
			}
			fn := zshFuncName(path...)
			fmt.Fprintf(&b, "%s() {\n", fn)
			b.WriteString("  local -a subcommands\n  subcommands=(\n")
			for _, sub := range c.Subcommands {
				fmt.Fprintf(&b, "    %s\n", zshDescribeItem(sub.Name, sub.Summary))
			}
			b.WriteString("  )\n  local context state state_descr line\n  typeset -A opt_args\n")
			b.WriteString("  _arguments -C \\\n")
			b.WriteString("    '(- *)'{-h,--help}'[Show help message and exit]' \\\n")
			b.WriteString("    '1:subcommand:->subcmd' \\\n")
			b.WriteString("    '*::arg:->args'\n")
			b.WriteString("  case \"$state\" in\n")
			b.WriteString("    subcmd) _describe -t subcommands 'subcommand' subcommands ;;\n")
			b.WriteString("    args)\n      case \"$line[1]\" in\n")
			for _, sub := range c.Subcommands {
				subFn := zshFuncName(append(append([]string{}, path...), sub.Name)...)
				fmt.Fprintf(&b, "        %s) %s ;;\n", sub.Name, subFn)
			}
			b.WriteString("      esac\n    ;;\n  esac\n}\n\n")
			return
		}

		cmdKey := strings.Join(path, ":")
		fn := zshFuncName(path...)
		fmt.Fprintf(&b, "%s() {\n  _arguments -s \\\n", fn)
		b.WriteString("    '(- *)'{-h,--help}'[Show help message and exit]'")
		for _, o := range c.Options {
			desc := zshEscapeBracket(o.Desc)
			if o.Bool {
				if o.Short != "" {
					fmt.Fprintf(&b, " \\\n    '(-%s --%s)'{-%s,--%s}'[%s]'", o.Short, o.Name, o.Short, o.Name, desc)
				} else {
					fmt.Fprintf(&b, " \\\n    '--%s[%s]'", o.Name, desc)
				}
				continue
			}
			action := " "
			if enumFn, ok := optEnumFunc[cmdKey+":"+o.Name]; ok {
				action = enumFn
			} else if o.FileKind != FileNone {
				action = zshFileAction(o.FileKind)
			}
			valSpec := fmt.Sprintf(":%s:%s", o.ValueName, action)
			if o.Short != "" {
				fmt.Fprintf(&b, " \\\n    '(-%s --%s)-%s[%s]%s' \\\n    '(-%s --%s)--%s=[%s]%s'",
					o.Short, o.Name, o.Short, desc, valSpec,
					o.Short, o.Name, o.Name, desc, valSpec)
			} else {
				fmt.Fprintf(&b, " \\\n    '--%s=[%s]%s'", o.Name, desc, valSpec)
			}
		}
		for idx, p := range c.Positionals {
			action := zshFileAction(p.FileKind)
			if p.Variadic {
				fmt.Fprintf(&b, " \\\n    '*:%s:%s'", zshEscapeSingle(p.Name), action)
			} else {
				fmt.Fprintf(&b, " \\\n    '%d:%s:%s'", idx+1, zshEscapeSingle(p.Name), action)
			}
		}
		b.WriteString("\n}\n\n")
	}

	for _, sub := range root.Subcommands {
		emitLeaf([]string{sub.Name}, sub)
	}

	b.WriteString("_resomatcha() {\n  local -a commands\n  commands=(\n")
	for _, sub := range root.Subcommands {
		fmt.Fprintf(&b, "    %s\n", zshDescribeItem(sub.Name, sub.Summary))
	}
	b.WriteString("  )\n  local context state state_descr line\n  typeset -A opt_args\n")
	b.WriteString("  _arguments -C \\\n")
	b.WriteString("    '(- *)'{-h,--help}'[Show help message and exit]' \\\n")
	b.WriteString("    '(- *)--version[Show version and exit]' \\\n")
	b.WriteString("    '1:command:->cmd' \\\n")
	b.WriteString("    '*::arg:->args'\n")
	b.WriteString("  case \"$state\" in\n")
	b.WriteString("    cmd) _describe -t commands 'resomatcha command' commands ;;\n")
	b.WriteString("    args)\n      case \"$line[1]\" in\n")
	for _, sub := range root.Subcommands {
		fmt.Fprintf(&b, "        %s) %s ;;\n", sub.Name, zshFuncName(sub.Name))
	}
	b.WriteString("      esac\n    ;;\n  esac\n}\n\n")
	b.WriteString("if [ \"$funcstack[1]\" = \"_resomatcha\" ]; then\n  _resomatcha \"$@\"\nelse\n  compdef _resomatcha resomatcha\nfi\n")
	return b.String()
}

func fishEscapeSingle(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

func fishEnumPrintfExpr(enums []dsp.EnumItem) string {
	var parts []string
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, `'`, `\'`)
	for _, e := range enums {
		// Use printf "%s\t%s\n" so Fish receives a real TAB separating value and description.
		parts = append(parts, fmt.Sprintf(`"%s" "%s"`, esc.Replace(e.Value), esc.Replace(e.Desc)))
	}
	return fmt.Sprintf(`(printf "%%s\t%%s\n" %s)`, strings.Join(parts, " "))
}

func fishFileExpr(fk FileKind) string {
	switch fk {
	case FileProfile:
		return `(__resomatcha_complete_ext "gtprofile|txt")`
	case FileWAV:
		return `(__resomatcha_complete_ext wav)`
	case FileZIP:
		return `(__resomatcha_complete_ext zip)`
	case FileDir:
		return "(__fish_complete_directories)"
	default:
		return "(__fish_complete_path)"
	}
}

// generateFishCompletion emits a static Fish completion script suitable for
// /usr/share/fish/vendor_completions.d/resomatcha.fish.
func generateFishCompletion(root *CommandSpec) string {
	var b strings.Builder
	parentSpaceList := strings.Join(root.parentSubcommandNames(), " ")

	b.WriteString(`# Fish completion for resomatcha (generated statically; no side effects).

function __resomatcha_cmd
  set -l tokens (commandline -opc)
  set -l n (count $tokens)
  if test $n -lt 2
    echo ""
    return
  end
  set -l cmd1 ""
  set -l cmd2 ""
  set -l i 2
  while test $i -le $n
    set -l tok $tokens[$i]
    if test "$tok" = "--"
      break
    end
    if string match -qr '^-' -- "$tok"
      set i (math $i + 1)
      continue
    end
    if test -z "$cmd1"
      set cmd1 "$tok"
    else if test -z "$cmd2"
      switch "$cmd1"
`)
	fmt.Fprintf(&b, "        case %s\n", parentSpaceList)
	b.WriteString(`          set cmd2 "$tok"
          break
      end
    end
    set i (math $i + 1)
  end
  if test -n "$cmd2"
    echo "$cmd1:$cmd2"
  else
    echo "$cmd1"
  end
end

function __resomatcha_is_cmd
  test (__resomatcha_cmd) = "$argv[1]"
end

function __resomatcha_not_seen
  set -l tokens (commandline -opc)
  set -l cur (commandline -ct)
  set -l n (count $tokens)
  if test $n -lt 2
    return 0
  end
  set -l limit $n
  if not string match -qr '^-' -- "$cur"
    set limit (math $n - 1)
  end
  if test $limit -lt 2
    return 0
  end
  for i in (seq 2 $limit)
    set -l tok $tokens[$i]
    if test "$tok" = "--"
      break
    end
    for opt in $argv
      if test "$tok" = "$opt"; or string match -q -- "$opt=*" "$tok"
        return 1
      end
    end
  end
  return 0
end

function __resomatcha_complete_ext
  set -l files (__fish_complete_path)
  test (count $files) -eq 0; and return
  string match -r -i -- '^[^\t]*\.(?:'"$argv[1]"')(?:\t.*)?$' $files
  string match -r -- '^[^\t]*/(?:\t.*)?$' $files
end

complete -c resomatcha -e
complete -c resomatcha -f

# Top-level flags and commands
complete -c resomatcha -n '__resomatcha_is_cmd ""' -f -s h -l help -d 'Show help message and exit'
complete -c resomatcha -n '__resomatcha_is_cmd ""' -f -l version -d 'Show version and exit'
`)
	for _, sub := range root.Subcommands {
		fmt.Fprintf(&b, "complete -c resomatcha -n '__resomatcha_is_cmd \"\"' -f -a '%s' -d '%s'\n",
			sub.Name, fishEscapeSingle(sub.Summary))
	}

	var emitFish func(prefix string, c *CommandSpec)
	emitFish = func(prefix string, c *CommandSpec) {
		if len(c.Subcommands) > 0 {
			fmt.Fprintf(&b, "\n# %s subcommands\n", prefix)
			fmt.Fprintf(&b, "complete -c resomatcha -n '__resomatcha_is_cmd %s' -f -s h -l help -d 'Show help message and exit'\n", prefix)
			for _, sub := range c.Subcommands {
				fmt.Fprintf(&b, "complete -c resomatcha -n '__resomatcha_is_cmd %s' -f -a '%s' -d '%s'\n",
					prefix, sub.Name, fishEscapeSingle(sub.Summary))
			}
			for _, sub := range c.Subcommands {
				emitFish(prefix+":"+sub.Name, sub)
			}
			return
		}

		fmt.Fprintf(&b, "\n# %s\n", prefix)
		cond := fmt.Sprintf("__resomatcha_is_cmd %s", prefix)
		fmt.Fprintf(&b, "complete -c resomatcha -n '%s' -f -s h -l help -d 'Show help message and exit'\n", cond)

		if len(c.Positionals) == 0 {
			fmt.Fprintf(&b, "complete -c resomatcha -n '%s' -f\n", cond)
		} else {
			firstKind := c.Positionals[0].FileKind
			allSame := true
			for _, p := range c.Positionals[1:] {
				if p.FileKind != firstKind {
					allSame = false
					break
				}
			}
			if !allSame {
				// Mixed positional types (e.g. source + destination, dir + archive): allow path/file traversal cleanly.
				fmt.Fprintf(&b, "complete -c resomatcha -n '%s' -f -a '(__fish_complete_path)'\n", cond)
			} else {
				fmt.Fprintf(&b, "complete -c resomatcha -n '%s' -f -a '%s'\n", cond, fishFileExpr(firstKind))
			}
		}

		for _, o := range c.Options {
			var line strings.Builder
			seenArgs := "--" + o.Name
			if o.Short != "" {
				seenArgs = "-" + o.Short + " " + seenArgs
			}
			optCond := fmt.Sprintf("%s; and __resomatcha_not_seen %s", cond, seenArgs)
			fmt.Fprintf(&line, "complete -c resomatcha -n '%s' -f", optCond)
			if o.Short != "" {
				fmt.Fprintf(&line, " -s %s", o.Short)
			}
			fmt.Fprintf(&line, " -l %s", o.Name)
			if !o.Bool {
				if len(o.Enums) > 0 {
					line.WriteString(" -r")
					if !o.FreeText {
						line.WriteString(" -k")
					}
					fmt.Fprintf(&line, " -a '%s'", fishEnumPrintfExpr(o.Enums))
				} else if o.FileKind != FileNone {
					fmt.Fprintf(&line, " -r -a '%s'", fishFileExpr(o.FileKind))
				} else {
					line.WriteString(" -r")
				}
			}
			fmt.Fprintf(&line, " -d '%s'\n", fishEscapeSingle(o.Desc))
			b.WriteString(line.String())
		}
	}

	for _, sub := range root.Subcommands {
		emitFish(sub.Name, sub)
	}
	return b.String()
}
