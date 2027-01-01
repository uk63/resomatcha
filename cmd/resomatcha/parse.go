package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	errHelpRequested    = errors.New("help requested")
	errVersionRequested = errors.New("version requested")
	negativeNumberRe    = regexp.MustCompile(`^-(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)$`)
)

type parsedArgs struct {
	Positionals []string
	Values      map[string]string
	Present     map[string]bool
}

func isNegativeNumber(s string) bool {
	return negativeNumberRe.MatchString(s)
}

func looksLikeKnownOption(spec *CommandSpec, s string) bool {
	if s == "-h" || s == "--help" || s == "--" {
		return true
	}
	if strings.HasPrefix(s, "--") && len(s) > 2 {
		name, _, _ := strings.Cut(s[2:], "=")
		return spec.findOptionLong(name) != nil
	}
	if strings.HasPrefix(s, "-") && len(s) == 2 {
		return spec.findOptionShort(s[1:]) != nil
	}
	return false
}

// parseCommandArgs parses options and positional arguments in any order.
// Supports --, --opt value, --opt=value, -o value, -o=value, negative numbers,
// options after/between positionals, and filenames with spaces/Unicode/leading hyphens.
func parseCommandArgs(spec *CommandSpec, args []string) (*parsedArgs, error) {
	res := &parsedArgs{
		Values:  make(map[string]string),
		Present: make(map[string]bool),
	}

	i := 0
	for i < len(args) {
		arg := args[i]
		i++

		if arg == "--" {
			res.Positionals = append(res.Positionals, args[i:]...)
			break
		}
		if arg == "-h" || arg == "--help" {
			return nil, errHelpRequested
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") || isNegativeNumber(arg) {
			res.Positionals = append(res.Positionals, arg)
			continue
		}

		var opt *OptionSpec
		var flagLabel string
		var inlineVal string
		var hasInline bool

		if strings.HasPrefix(arg, "--") {
			rawName, val, eq := strings.Cut(arg[2:], "=")
			opt = spec.findOptionLong(rawName)
			flagLabel = "--" + rawName
			inlineVal, hasInline = val, eq
		} else {
			// Short option: -o value or -o=value
			rawShort, val, eq := strings.Cut(arg[1:], "=")
			if len(rawShort) == 1 {
				opt = spec.findOptionShort(rawShort)
			}
			flagLabel = "-" + rawShort
			inlineVal, hasInline = val, eq
		}

		if opt == nil {
			return nil, fmt.Errorf("unknown option: %s", arg)
		}

		if opt.Bool {
			if hasInline {
				return nil, fmt.Errorf("%s takes no value", flagLabel)
			}
			res.Present[opt.Name] = true
			res.Values[opt.Name] = "1"
			continue
		}

		var val string
		if hasInline {
			val = inlineVal
		} else {
			if i >= len(args) {
				return nil, fmt.Errorf("missing value for %s", flagLabel)
			}
			next := args[i]
			if !isNegativeNumber(next) && looksLikeKnownOption(spec, next) {
				return nil, fmt.Errorf("missing value for %s", flagLabel)
			}
			val = next
			i++
		}
		res.Present[opt.Name] = true
		res.Values[opt.Name] = val
	}

	for _, opt := range spec.Options {
		if opt.Required && !res.Present[opt.Name] {
			if opt.Short != "" {
				return nil, fmt.Errorf("-%s / --%s is required", opt.Short, opt.Name)
			}
			return nil, fmt.Errorf("--%s is required", opt.Name)
		}
	}

	if err := validatePositionalCount(spec, len(res.Positionals)); err != nil {
		return nil, err
	}
	return res, nil
}

func validatePositionalCount(spec *CommandSpec, got int) error {
	if len(spec.Positionals) == 0 {
		if got != 0 {
			return fmt.Errorf("unexpected argument(s): expected none, got %d", got)
		}
		return nil
	}
	last := spec.Positionals[len(spec.Positionals)-1]
	if last.Variadic {
		minReq := len(spec.Positionals) - 1 + max(1, last.MinCount)
		if got < minReq {
			return fmt.Errorf("expected at least %d positional argument(s), got %d", minReq, got)
		}
		return nil
	}
	if got != len(spec.Positionals) {
		names := make([]string, len(spec.Positionals))
		for i, p := range spec.Positionals {
			names[i] = "<" + p.Name + ">"
		}
		return fmt.Errorf("expected %s (%d argument(s), got %d)", strings.Join(names, " "), len(spec.Positionals), got)
	}
	return nil
}
