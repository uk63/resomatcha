package main

import (
	"fmt"
	"io"
	"strings"
)

func formatPositionalUsage(pos []PositionalSpec) string {
	parts := make([]string, 0, len(pos))
	for _, p := range pos {
		if p.Variadic {
			if p.MinCount >= 2 {
				parts = append(parts, "<"+p.Name+"1> <"+p.Name+"2> [...]")
			} else {
				parts = append(parts, "<"+p.Name+"...>")
			}
		} else {
			parts = append(parts, "<"+p.Name+">")
		}
	}
	return strings.Join(parts, " ")
}

func writeHelp(w io.Writer, path []*CommandSpec) {
	cmd := path[len(path)-1]
	cmdNames := make([]string, len(path))
	for i, c := range path {
		cmdNames[i] = c.Name
	}
	full := strings.Join(cmdNames, " ")

	// Usage line
	var usage strings.Builder
	usage.WriteString("usage: ")
	usage.WriteString(full)
	if len(cmd.Subcommands) > 0 {
		subNames := make([]string, len(cmd.Subcommands))
		for i, s := range cmd.Subcommands {
			subNames[i] = s.Name
		}
		usage.WriteString(" <")
		usage.WriteString(strings.Join(subNames, "|"))
		usage.WriteString("> [args...]")
	} else {
		if len(cmd.Positionals) > 0 {
			usage.WriteString(" ")
			usage.WriteString(formatPositionalUsage(cmd.Positionals))
		}
		if len(cmd.Options) > 0 {
			usage.WriteString(" [options]")
		}
	}
	fmt.Fprintln(w, usage.String())

	if cmd.Description != "" {
		fmt.Fprintf(w, "\n%s\n", cmd.Description)
	} else if cmd.Summary != "" {
		fmt.Fprintf(w, "\n%s\n", cmd.Summary)
	}

	if len(cmd.Subcommands) > 0 {
		fmt.Fprintln(w, "\nCommands:")
		maxW := 0
		for _, sub := range cmd.Subcommands {
			if len(sub.Name) > maxW {
				maxW = len(sub.Name)
			}
		}
		for _, sub := range cmd.Subcommands {
			fmt.Fprintf(w, "  %-*s  %s\n", maxW, sub.Name, sub.Summary)
		}
	}

	fmt.Fprintln(w, "\nOptions:")
	type optRow struct {
		left string
		desc string
	}
	var rows []optRow
	if len(path) == 1 {
		rows = append(rows, optRow{left: "--version", desc: "Show version and exit"})
	}
	rows = append(rows, optRow{left: "-h, --help", desc: "Show this help message and exit"})
	for _, opt := range cmd.Options {
		var left strings.Builder
		if opt.Short != "" {
			left.WriteString("-" + opt.Short + ", ")
		}
		left.WriteString("--" + opt.Name)
		if !opt.Bool {
			left.WriteString(" <" + opt.ValueName + ">")
		}
		var desc strings.Builder
		desc.WriteString(opt.Desc)
		var meta []string
		if opt.Required {
			meta = append(meta, "required")
		}
		if opt.Default != "" {
			meta = append(meta, "default: "+opt.Default)
		}
		if len(opt.Enums) > 0 && len(opt.Enums) <= 6 {
			vals := make([]string, len(opt.Enums))
			for i, e := range opt.Enums {
				vals[i] = e.Value
			}
			meta = append(meta, strings.Join(vals, "|"))
		}
		if len(meta) > 0 {
			desc.WriteString(" (" + strings.Join(meta, "; ") + ")")
		}
		rows = append(rows, optRow{left: left.String(), desc: desc.String()})
	}
	maxLeft := 0
	for _, r := range rows {
		if len(r.left) > maxLeft {
			maxLeft = len(r.left)
		}
	}
	for _, r := range rows {
		fmt.Fprintf(w, "  %-*s  %s\n", maxLeft, r.left, r.desc)
	}

	// Print named presets when the command accepts --instrument.
	for _, opt := range cmd.Options {
		if opt.Name == "instrument" && len(opt.Enums) > 0 {
			fmt.Fprintln(w, "\nInstruments:")
			maxSlug := 0
			for _, e := range opt.Enums {
				if len(e.Value) > maxSlug {
					maxSlug = len(e.Value)
				}
			}
			for _, e := range opt.Enums {
				fmt.Fprintf(w, "  %-*s  %s\n", maxSlug, e.Value, e.Desc)
			}
			break
		}
	}

	if len(cmd.Examples) > 0 {
		fmt.Fprintln(w, "\nExamples:")
		for _, ex := range cmd.Examples {
			fmt.Fprintf(w, "  %s\n", ex)
		}
	}
}
