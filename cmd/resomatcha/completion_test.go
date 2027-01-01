package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/uk63/resomatcha/internal/dsp"
)

func TestCompletionGenerationDeterminismAndSafety(t *testing.T) {
	r := newTestRunner("", nil)
	root := RootSpec()

	forbidden := []string{
		"eval ",
		"sudo ",
		"arecord",
		"resomatcha-dsp",
		"resomatcha-studio",
		"resomatcha-audio-ctl",
		"curl ",
		"wget ",
	}

	for _, shell := range []string{"bash", "zsh", "fish"} {
		out1, _ := invokeRoot(t, r, 0, "completion", shell)
		out2, _ := invokeRoot(t, r, 0, "completion", shell)
		if out1 != out2 {
			t.Fatalf("%s completion output is not deterministic", shell)
		}
		if len(out1) < 500 {
			t.Fatalf("%s completion unexpectedly short: %d bytes", shell, len(out1))
		}
		for _, bad := range forbidden {
			if strings.Contains(out1, bad) {
				t.Fatalf("%s completion contains forbidden pattern %q", shell, bad)
			}
		}
		// Must include all top-level commands, all 12 instruments, all 6 pickups, all algorithms, all gain-safety policies.
		for _, cmd := range root.Subcommands {
			if !strings.Contains(out1, cmd.Name) {
				t.Fatalf("%s completion missing top-level command %q", shell, cmd.Name)
			}
			for _, sub := range cmd.Subcommands {
				if !strings.Contains(out1, sub.Name) {
					t.Fatalf("%s completion missing subcommand %q", shell, sub.Name)
				}
			}
		}
		for _, inst := range dsp.Instruments {
			if !strings.Contains(out1, inst.Slug) {
				t.Fatalf("%s completion missing instrument %q", shell, inst.Slug)
			}
		}
		for _, pk := range dsp.Pickups {
			if !strings.Contains(out1, pk.Slug) {
				t.Fatalf("%s completion missing pickup %q", shell, pk.Slug)
			}
		}
		for _, alg := range dsp.Algorithms {
			if !strings.Contains(out1, alg.Value) {
				t.Fatalf("%s completion missing algorithm %q", shell, alg.Value)
			}
		}
		for _, gs := range dsp.GainSafetyPolicies {
			if !strings.Contains(out1, gs.Value) {
				t.Fatalf("%s completion missing gain-safety %q", shell, gs.Value)
			}
		}

		// Syntax check with available host shells (bash / zsh / fish).
		if bin, err := exec.LookPath(shell); err == nil {
			cmd := exec.Command(bin, "-n")
			cmd.Stdin = strings.NewReader(out1)
			if synOut, synErr := cmd.CombinedOutput(); synErr != nil {
				t.Fatalf("%s -n failed: %v\n%s", shell, synErr, string(synOut))
			}
		}
	}
}

func TestBashCompletionSplitEqualsPreservesEquals(t *testing.T) {
	r := newTestRunner("", nil)
	out, _ := invokeRoot(t, r, 0, "completion", "bash")
	if !strings.Contains(out, `val_prefix="="`) {
		t.Fatalf("bash completion should preserve '=' prefix when COMP_WORDBREAKS splits '='")
	}
	if !strings.Contains(out, `_resomatcha_complete_options`) || !strings.Contains(out, `used_opts`) {
		t.Fatalf("bash completion should filter already-specified options")
	}
	if strings.Contains(out, `*:-h|*|--help)`) || !strings.Contains(out, `*:-h|*:--help)`) {
		t.Fatalf("bash completion option alias pattern must scope --help with '*:--help'")
	}
	if strings.Contains(out, `${prefix}${quote}${item}`) {
		t.Fatalf("bash completion must not blindly prepend opening quote to unprefixed COMPREPLY entries")
	}
}

func TestZshAndFishCompletionQuotingAndFiltering(t *testing.T) {
	r := newTestRunner("", nil)
	zshOut, _ := invokeRoot(t, r, 0, "completion", "zsh")
	if strings.Contains(zshOut, "_files -g '") {
		t.Fatalf("zsh completion must not nest single quotes inside single-quoted _arguments specs")
	}
	if !strings.Contains(zshOut, `_files -g "*.gtprofile *.GTPROFILE *.txt *.TXT"`) {
		t.Fatalf("zsh completion missing double-quoted profile glob")
	}
	// Verify all enum helpers were derived from CommandSpec.
	for _, fn := range []string{
		"_resomatcha_enum_algorithm()",
		"_resomatcha_enum_rate()",
		"_resomatcha_enum_gain_safety()",
		"_resomatcha_enum_instrument()",
		"_resomatcha_enum_pickup()",
		"_resomatcha_enum_noise()",
		"_resomatcha_enum_role()",
		"_resomatcha_enum_method()",
	} {
		if !strings.Contains(zshOut, fn) {
			t.Fatalf("zsh completion missing auto-derived helper %s", fn)
		}
	}

	fishOut, _ := invokeRoot(t, r, 0, "completion", "fish")
	if !strings.Contains(fishOut, `printf "%s\t%s\n"`) {
		t.Fatalf("fish completion must emit tab-separated value/description pairs via printf format string")
	}
	if strings.Contains(fishOut, " -F") {
		t.Fatalf("fish completion must not use -F which leaks unfiltered files into extension-filtered positionals")
	}
	if strings.Contains(fishOut, "__fish_command_without_completions") {
		t.Fatalf("fish completion must not interpolate raw commandline tokens into complete -C")
	}
	if !strings.Contains(fishOut, "__fish_complete_path") {
		t.Fatalf("fish completion must delegate path completion to __fish_complete_path")
	}
	if !strings.Contains(fishOut, "function __resomatcha_complete_ext") {
		t.Fatalf("fish completion should use unified __resomatcha_complete_ext helper")
	}
	if !strings.Contains(fishOut, "test (count $files) -eq 0; and return") {
		t.Fatalf("fish completion must return early on empty candidates before string match")
	}
	if strings.Contains(fishOut, "' -- $files") {
		t.Fatalf("fish completion must not pass a redundant second '--' to string match")
	}
	if !strings.Contains(fishOut, `'^[^\t]*\.(?:'"$argv[1]"')(?:\t.*)?$'`) {
		t.Fatalf("fish completion must anchor extension match strictly before tab description column")
	}
	if !strings.Contains(fishOut, "complete -c resomatcha -f") {
		t.Fatalf("fish completion missing global -f suppression")
	}
}

func TestCLISpecDefaultsMatchDSPDefaults(t *testing.T) {
	root := RootSpec()
	irDef := dsp.DefaultIROptions()
	irCmd := root.findSubcommand("ir")
	if irCmd == nil {
		t.Fatal("missing ir command")
	}
	wantIR := map[string]string{
		"algorithm":            irDef.Algorithm,
		"rate":                 "48000",
		"weight":               "100",
		"regularization-floor": "-40",
		"gain-safety":          irDef.GainSafety,
		"max-correction":       "12",
	}
	for name, want := range wantIR {
		opt := irCmd.findOptionLong(name)
		if opt == nil || opt.Default != want {
			t.Fatalf("ir --%s default = %q, want %q", name, opt.Default, want)
		}
	}
	capCmd := root.findSubcommand("capture").findSubcommand("classic")
	if got := capCmd.findOptionLong("instrument").Default; got != dsp.DefaultInstrumentSlug() {
		t.Fatalf("capture classic --instrument default = %q, want %q", got, dsp.DefaultInstrumentSlug())
	}
	if got := capCmd.findOptionLong("pickup").Default; got != dsp.DefaultPickupSlug() {
		t.Fatalf("capture classic --pickup default = %q, want %q", got, dsp.DefaultPickupSlug())
	}
}
