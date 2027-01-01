// Command resomatcha is the unified public CLI for ResoMatcha IR generation,
// WAV profile capture, positional quality diagnostics, profile library management,
// and shell completion generation.
package main

import (
	"strconv"

	"github.com/uk63/resomatcha/internal/dsp"
)

// FileKind classifies expected file/directory completion targets for options and positionals.
type FileKind int

const (
	FileNone FileKind = iota
	FileAny
	FileDir
	FileProfile
	FileWAV
	FileZIP
	FileOutWAV
	FileOutProfile
	FileOutZIP
)

// OptionSpec defines one CLI option shared across argument parsing, help text, and shell completions.
type OptionSpec struct {
	Name      string
	Short     string
	ValueName string
	Desc      string
	Bool      bool
	Required  bool
	Default   string
	Enums     []dsp.EnumItem
	EnumLabel string // label used by Zsh _describe; defaults to Name when empty
	FreeText  bool   // allow arbitrary strings in addition to enum suggestions (e.g. library add --pickup)
	FileKind  FileKind
}

// PositionalSpec defines a positional argument slot.
type PositionalSpec struct {
	Name     string
	Variadic bool
	MinCount int
	FileKind FileKind
}

// CommandSpec defines a command or subcommand in the unified CLI tree.
type CommandSpec struct {
	Name        string
	Summary     string
	Description string
	Examples    []string
	Subcommands []*CommandSpec
	Options     []OptionSpec
	Positionals []PositionalSpec
}

func formatDefaultFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func optProfileOutput() OptionSpec {
	return OptionSpec{
		Name:      "output",
		Short:     "o",
		ValueName: "FILE",
		Desc:      "Output profile path (never overwrites)",
		Required:  true,
		FileKind:  FileOutProfile,
	}
}

func optInstrument(instEnums []dsp.EnumItem, required bool) OptionSpec {
	o := OptionSpec{
		Name:      "instrument",
		ValueName: "PRESET",
		Desc:      "Instrument and tuning preset (name or ID 0..11)",
		Required:  required,
		Enums:     instEnums,
		EnumLabel: "instrument preset",
	}
	if !required {
		o.Default = dsp.DefaultInstrumentSlug()
	}
	return o
}

func optPickup(pickupEnums []dsp.EnumItem, required bool) OptionSpec {
	o := OptionSpec{
		Name:      "pickup",
		ValueName: "SELECTOR",
		Desc:      "Pickup selector metadata (name or ID 0..5)",
		Required:  required,
		Enums:     pickupEnums,
		EnumLabel: "pickup selector",
	}
	if !required {
		o.Default = dsp.DefaultPickupSlug()
	}
	return o
}

func optNoise(required bool) OptionSpec {
	o := OptionSpec{
		Name:      "noise",
		ValueName: "DB",
		Desc:      "Harmonic SNR noise gate in dB (0=off or 18..36)",
		Required:  required,
		Enums:     dsp.NoiseEnumItems,
		EnumLabel: "noise threshold",
	}
	if !required {
		o.Default = formatDefaultFloat(dsp.DefaultNoiseDB)
	}
	return o
}

func optChannel() OptionSpec {
	return OptionSpec{
		Name:      "channel",
		ValueName: "N",
		Desc:      "1-based WAV channel for multi-channel input (1..16)",
	}
}

// RootSpec builds the single-source-of-truth command tree used by argument parsing,
// help rendering, and Bash/Zsh/Fish completion generation.
func RootSpec() *CommandSpec {
	irDef := dsp.DefaultIROptions()
	instEnums := dsp.InstrumentEnumItems()
	pickupEnums := dsp.PickupEnumItems()

	return &CommandSpec{
		Name:        "resomatcha",
		Summary:     "Tone-matching IR, WAV capture, quality, and profile library CLI",
		Description: "Generate tone-matching impulse responses, capture guitar and bass profiles from WAV recordings, inspect positional quality, manage profile libraries, and emit shell completions.",
		Examples: []string{
			"resomatcha ir source.gtprofile target.gtprofile -o output.wav",
			"resomatcha capture classic input.wav -o output.gtprofile --instrument guitar-6",
			"resomatcha quality positional.gtprofile",
			"resomatcha library inspect profile.gtprofile",
			"resomatcha completion bash",
		},
		Subcommands: []*CommandSpec{
			{
				Name:        "ir",
				Summary:     "Generate a tone-matching impulse response WAV from two profiles",
				Description: "Compute a mono 32-bit float impulse response WAV matching source to target. Never overwrites an existing output file.\nNote: --weight sets Spectral Morph percentage (0..100), not linear dry/wet Blend.",
				Examples: []string{
					"resomatcha ir source.gtprofile target.gtprofile -o output.wav",
					"resomatcha ir source.gtprofile target.gtprofile --output output.wav --algorithm regularized --rate 48000 --weight 75 --gain-safety trim",
				},
				Positionals: []PositionalSpec{
					{Name: "source", FileKind: FileProfile},
					{Name: "target", FileKind: FileProfile},
				},
				Options: []OptionSpec{
					{Name: "output", Short: "o", ValueName: "FILE", Desc: "Output impulse response WAV path (never overwrites)", Required: true, FileKind: FileOutWAV},
					{Name: "algorithm", ValueName: "NAME", Desc: "Matching algorithm", Default: irDef.Algorithm, Enums: dsp.Algorithms, EnumLabel: "algorithm"},
					{Name: "rate", ValueName: "HZ", Desc: "Sample rate in Hz (reference requires 48000)", Default: strconv.Itoa(irDef.Rate), Enums: dsp.SampleRates, EnumLabel: "sample rate"},
					{Name: "weight", ValueName: "0..100", Desc: "Spectral Morph weight in percent (not linear Blend)", Default: formatDefaultFloat(irDef.Weight)},
					{Name: "profile-gain", Desc: "Apply profile gain matching", Bool: true},
					{Name: "confidence", Desc: "Enable confidence-weighted matching", Bool: true},
					{Name: "equal-positions", Desc: "Weight guided positions equally (GTP3/GTP4)", Bool: true},
					{Name: "regularization-floor", ValueName: "DB", Desc: "Regularization floor in dB (-60..-20)", Default: formatDefaultFloat(irDef.RegularizationFloor)},
					{Name: "gain-safety", ValueName: "POLICY", Desc: "Excessive IR gain safety policy", Default: irDef.GainSafety, Enums: dsp.GainSafetyPolicies, EnumLabel: "gain safety policy"},
					{Name: "max-correction", ValueName: "DB", Desc: "Maximum spectral correction in dB (3..24)", Default: formatDefaultFloat(irDef.MaxCorrection)},
				},
			},
			{
				Name:        "capture",
				Summary:     "Capture instrument tone profiles from WAV recordings",
				Description: "Analyze dry guitar or bass WAV recordings into ResoMatcha .gtprofile files or validate individual guided takes.",
				Subcommands: []*CommandSpec{
					{
						Name:        "classic",
						Summary:     "Capture a profile from a single 2-80 second dry WAV",
						Description: "Capture a tone profile from one 2-80 second dry WAV recording. Never overwrites an existing output file.",
						Examples: []string{
							"resomatcha capture classic input.wav -o output.gtprofile",
							"resomatcha capture classic input.wav -o output.gtprofile --instrument bass-4-drop-c-sharp --pickup bridge --channel 5",
						},
						Positionals: []PositionalSpec{
							{Name: "input.wav", FileKind: FileWAV},
						},
						Options: []OptionSpec{
							optProfileOutput(),
							optInstrument(instEnums, false),
							optPickup(pickupEnums, false),
							optNoise(false),
							optChannel(),
							{Name: "reference", Desc: "Reference 48000 Hz capture mode (requires guitar-6 and noise 0)", Bool: true},
						},
					},
					{
						Name:        "guided",
						Summary:     "Capture a positional profile from one 2-3 second WAV per fret position",
						Description: "Capture a positional tone profile from one 2-3 second WAV per fretboard position in low-to-high string order. Never overwrites an existing output file.",
						Examples: []string{
							"resomatcha capture guided -o output.gtprofile take01.wav take02.wav ...",
							"resomatcha capture guided --instrument guitar-6-drop-c-sharp -o output.gtprofile takes/*.wav",
						},
						Positionals: []PositionalSpec{
							{Name: "wav", Variadic: true, MinCount: 1, FileKind: FileWAV},
						},
						Options: []OptionSpec{
							optProfileOutput(),
							optInstrument(instEnums, false),
							optPickup(pickupEnums, false),
							optNoise(false),
							optChannel(),
						},
					},
					{
						Name:        "check-note",
						Summary:     "Validate a single guided capture note WAV against expected pitch",
						Description: "Check pitch accuracy, clipping, and noise telemetry for one guided-capture note WAV and print JSON diagnostics.",
						Examples: []string{
							"resomatcha capture check-note take01.wav --position 1",
							"resomatcha capture check-note take01.wav --instrument bass-4-drop-c-sharp --position 1 --channel 5",
						},
						Positionals: []PositionalSpec{
							{Name: "input.wav", FileKind: FileWAV},
						},
						Options: []OptionSpec{
							{Name: "position", ValueName: "N", Desc: "1-based fretboard position index", Required: true},
							optInstrument(instEnums, false),
							optNoise(false),
							optChannel(),
						},
					},
				},
			},
			{
				Name:        "quality",
				Summary:     "Compute per-position quality diagnostics CSV for a guided profile",
				Description: "Analyze a positional (GTP3/GTP4) profile and print per-position quality metrics as CSV to stdout.",
				Examples: []string{
					"resomatcha quality positional.gtprofile",
				},
				Positionals: []PositionalSpec{
					{Name: "profile", FileKind: FileProfile},
				},
			},
			{
				Name:        "library",
				Summary:     "Inspect, convert, merge, organize, and back up profile libraries",
				Description: "Manage ResoMatcha .gtprofile and compatible plain-text XT profiles and ZIP backups without a running Studio.",
				Subcommands: []*CommandSpec{
					{
						Name:    "inspect",
						Summary: "Print profile format and metadata as JSON",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
						},
					},
					{
						Name:    "convert",
						Summary: "Convert a profile to canonical ResoMatcha format",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
					},
					{
						Name:    "export-xt",
						Summary: "Export a profile as plain-text XT format",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
					},
					{
						Name:    "export-gtp1",
						Summary: "Export a profile as GTP1 format",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
					},
					{
						Name:    "export-gtp2",
						Summary: "Export a profile as GTP2 format",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
					},
					{
						Name:    "strip-metadata",
						Summary: "Write a copy of a profile without GTM1 capture metadata",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
					},
					{
						Name:    "merge",
						Summary: "Merge two or more compatible aggregate profiles",
						Positionals: []PositionalSpec{
							{Name: "destination", FileKind: FileOutProfile},
							{Name: "sources", Variadic: true, MinCount: 2, FileKind: FileProfile},
						},
					},
					{
						Name:    "merge-positions",
						Summary: "Merge two or more compatible positional profiles",
						Positionals: []PositionalSpec{
							{Name: "destination", FileKind: FileOutProfile},
							{Name: "sources", Variadic: true, MinCount: 2, FileKind: FileProfile},
						},
					},
					{
						Name:    "annotate",
						Summary: "Attach verified GTM1 capture metadata to a profile",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileOutProfile},
						},
						Options: []OptionSpec{
							{Name: "method", ValueName: "METHOD", Desc: "Capture method", Required: true, Enums: dsp.CaptureMethodEnumItems, EnumLabel: "capture method"},
							optInstrument(instEnums, true),
							optPickup(pickupEnums, true),
							{Name: "rate", ValueName: "HZ", Desc: "Sample rate in Hz", Required: true, Enums: dsp.SampleRates, EnumLabel: "sample rate"},
							optNoise(true),
							{Name: "confirm-capture-settings", Desc: "Confirm capture metadata matches actual recording", Bool: true, Required: true},
						},
					},
					{
						Name:    "add",
						Summary: "Add a profile to a library directory and update its catalog",
						Positionals: []PositionalSpec{
							{Name: "source", FileKind: FileProfile},
							{Name: "destination", FileKind: FileDir},
						},
						Options: []OptionSpec{
							{Name: "role", ValueName: "ROLE", Desc: "Library role folder", Required: true, Enums: dsp.RoleItems, EnumLabel: "library role"},
							{Name: "name", ValueName: "NAME", Desc: "Profile display name", Required: true},
							{Name: "pickup", ValueName: "LABEL", Desc: "Optional pickup label", Enums: pickupEnums, EnumLabel: "pickup selector", FreeText: true},
						},
					},
					{
						Name:    "pack",
						Summary: "Pack a profile library directory into a ZIP backup",
						Positionals: []PositionalSpec{
							{Name: "directory", FileKind: FileDir},
							{Name: "output.zip", FileKind: FileOutZIP},
						},
					},
					{
						Name:    "unpack",
						Summary: "Restore a profile library backup ZIP into a new directory",
						Positionals: []PositionalSpec{
							{Name: "archive.zip", FileKind: FileZIP},
							{Name: "destination", FileKind: FileDir},
						},
					},
				},
			},
			{
				Name:        "completion",
				Summary:     "Generate shell completion scripts (bash, zsh, fish)",
				Description: "Print a static, side-effect-free tab-completion script for Bash, Zsh, or Fish to stdout.",
				Examples: []string{
					"resomatcha completion bash",
					"resomatcha completion zsh",
					"resomatcha completion fish",
				},
				Subcommands: []*CommandSpec{
					{Name: "bash", Summary: "Generate Bash completion script"},
					{Name: "zsh", Summary: "Generate Zsh completion script"},
					{Name: "fish", Summary: "Generate Fish completion script"},
				},
			},
		},
	}
}

func (c *CommandSpec) findSubcommand(name string) *CommandSpec {
	for _, sub := range c.Subcommands {
		if sub.Name == name {
			return sub
		}
	}
	return nil
}

func (c *CommandSpec) findOptionLong(name string) *OptionSpec {
	for i := range c.Options {
		if c.Options[i].Name == name {
			return &c.Options[i]
		}
	}
	return nil
}

func (c *CommandSpec) findOptionShort(short string) *OptionSpec {
	for i := range c.Options {
		if c.Options[i].Short != "" && c.Options[i].Short == short {
			return &c.Options[i]
		}
	}
	return nil
}

func (c *CommandSpec) parentSubcommandNames() []string {
	var names []string
	for _, sub := range c.Subcommands {
		if len(sub.Subcommands) > 0 {
			names = append(names, sub.Name)
		}
	}
	return names
}
