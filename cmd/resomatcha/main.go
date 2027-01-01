package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/library"
)

type runner struct {
	dspDir  string
	execDSP func(bin string, args []string) error
}

func defaultRunner() runner {
	return runner{
		dspDir:  os.Getenv("RESOMATCHA_BUILD_DIR"),
		execDSP: dsp.Exec,
	}
}

func parseStrictFloat(raw, name string) (float64, error) {
	s := strings.TrimSpace(raw)
	if strings.ContainsAny(s, "xX_") {
		return 0, fmt.Errorf("invalid number for --%s: %q", name, raw)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number for --%s: %q", name, raw)
	}
	return v, nil
}

func parseStrictInt(raw, name string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid integer for --%s: %q", name, raw)
	}
	return v, nil
}

func (r runner) runDSP(args []string) error {
	bin, err := dsp.ResolveBinary(r.dspDir)
	if err != nil {
		return err
	}
	return r.execDSP(bin, args)
}

func (r runner) runIR(p *parsedArgs) error {
	opts := dsp.DefaultIROptions()
	opts.Source = p.Positionals[0]
	opts.Target = p.Positionals[1]
	opts.Output = p.Values["output"]
	if p.Present["algorithm"] {
		alg, err := dsp.ParseAlgorithm(p.Values["algorithm"])
		if err != nil {
			return err
		}
		opts.Algorithm = alg
	}
	if p.Present["rate"] {
		rate, err := dsp.ParseSampleRate(p.Values["rate"])
		if err != nil {
			return err
		}
		opts.Rate = rate
	}
	if p.Present["weight"] {
		w, err := parseStrictFloat(p.Values["weight"], "weight")
		if err != nil {
			return err
		}
		opts.Weight = w
	}
	opts.ProfileGain = p.Present["profile-gain"]
	opts.Confidence = p.Present["confidence"]
	opts.EqualPositions = p.Present["equal-positions"]
	if p.Present["regularization-floor"] {
		rf, err := parseStrictFloat(p.Values["regularization-floor"], "regularization-floor")
		if err != nil {
			return err
		}
		opts.RegularizationFloor = rf
	}
	if p.Present["gain-safety"] {
		gs, err := dsp.ParseGainSafety(p.Values["gain-safety"])
		if err != nil {
			return err
		}
		opts.GainSafety = gs
	}
	if p.Present["max-correction"] {
		mc, err := parseStrictFloat(p.Values["max-correction"], "max-correction")
		if err != nil {
			return err
		}
		opts.MaxCorrection = mc
	}
	args, err := opts.Args()
	if err != nil {
		return err
	}
	return r.runDSP(args)
}

func (r runner) runCapture(sub string, p *parsedArgs) error {
	capDef := dsp.DefaultCaptureSettings()
	instID := capDef.Instrument
	if p.Present["instrument"] {
		inst, err := dsp.ParseInstrument(p.Values["instrument"])
		if err != nil {
			return err
		}
		instID = inst.ID
	}
	noise := capDef.Noise
	if p.Present["noise"] {
		v, err := parseStrictFloat(p.Values["noise"], "noise")
		if err != nil {
			return err
		}
		noise = v
	}
	channel := capDef.Channel
	if p.Present["channel"] {
		v, err := parseStrictInt(p.Values["channel"], "channel")
		if err != nil {
			return err
		}
		if v < dsp.ChannelMin || v > dsp.ChannelMax {
			return fmt.Errorf("--channel must be between %d and %d", dsp.ChannelMin, dsp.ChannelMax)
		}
		channel = v
	}

	if sub == "check-note" {
		pos, err := parseStrictInt(p.Values["position"], "position")
		if err != nil {
			return err
		}
		args, err := (dsp.CheckNoteOptions{
			Instrument: instID,
			Position:   pos,
			Noise:      noise,
			Channel:    channel,
			WAV:        p.Positionals[0],
		}).Args()
		if err != nil {
			return err
		}
		return r.runDSP(args)
	}

	pickupID := capDef.Pickup
	if p.Present["pickup"] {
		pk, err := dsp.ParsePickup(p.Values["pickup"])
		if err != nil {
			return err
		}
		pickupID = pk.ID
	}
	args, err := (dsp.CaptureOptions{
		Mode:       sub,
		Output:     p.Values["output"],
		Instrument: instID,
		Pickup:     pickupID,
		Noise:      noise,
		Channel:    channel,
		Reference:  p.Present["reference"],
		WAVs:       p.Positionals,
	}).Args()
	if err != nil {
		return err
	}
	return r.runDSP(args)
}

func (r runner) runQuality(p *parsedArgs) error {
	args, err := (dsp.QualityOptions{Profile: p.Positionals[0]}).Args()
	if err != nil {
		return err
	}
	return r.runDSP(args)
}

func parseAnnotateMetadata(p *parsedArgs) (*library.CaptureMetadata, error) {
	m := &library.CaptureMetadata{}
	method, err := dsp.ParseCaptureMethod(p.Values["method"])
	if err != nil {
		return nil, err
	}
	m.Method = method
	inst, err := dsp.ParseInstrument(p.Values["instrument"])
	if err != nil {
		return nil, err
	}
	m.Instrument = inst.ID
	pk, err := dsp.ParsePickup(p.Values["pickup"])
	if err != nil {
		return nil, err
	}
	m.Pickup = pk.ID
	rate, err := parseStrictFloat(p.Values["rate"], "rate")
	if err != nil {
		return nil, err
	}
	m.Rate = rate
	noise, err := parseStrictFloat(p.Values["noise"], "noise")
	if err != nil {
		return nil, err
	}
	m.Noise = noise
	return m, nil
}

func runLibrary(sub string, p *parsedArgs, out io.Writer) error {
	var msg string
	var err error
	pos := p.Positionals
	switch sub {
	case "inspect":
		data, err := library.InspectFile(pos[0])
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	case "add":
		msg, err = library.AddCapture(pos[0], pos[1], p.Values["role"], p.Values["name"], p.Values["pickup"])
	case "pack":
		var data []byte
		var n int
		data, n, err = library.PackLibrary(pos[0])
		if err == nil {
			err = library.Publish(pos[1], data, false)
		}
		msg = fmt.Sprintf("Packed %d profiles", n)
	case "unpack":
		var n int
		n, err = library.UnpackLibrary(pos[0], pos[1])
		msg = fmt.Sprintf("Restored %d profiles", n)
	case "merge", "merge-positions":
		var data []byte
		data, msg, err = library.MergeFiles(sub, pos[1:])
		if err == nil {
			err = library.Publish(pos[0], data, false)
		}
	default:
		var m *library.CaptureMetadata
		if sub == "annotate" {
			m, err = parseAnnotateMetadata(p)
			if err != nil {
				return err
			}
		}
		data, err := library.ConvertProfile(pos[0], sub, m)
		if err != nil {
			return err
		}
		return library.Publish(pos[1], data, false)
	}
	if err == nil {
		_, err = fmt.Fprintln(out, msg)
	}
	return err
}

func (r runner) run(args []string, out, stderr io.Writer) int {
	root := RootSpec()
	if len(args) == 0 {
		writeHelp(stderr, []*CommandSpec{root})
		return 2
	}

	first := args[0]
	if first == "-h" || first == "--help" {
		writeHelp(out, []*CommandSpec{root})
		return 0
	}
	if first == "--version" || first == "-V" {
		fmt.Fprintf(out, "resomatcha %s\n", library.Version)
		return 0
	}

	cmd := root.findSubcommand(first)
	if cmd == nil {
		writeHelp(stderr, []*CommandSpec{root})
		fmt.Fprintf(stderr, "Error: unknown command %q\n", first)
		return 2
	}
	path := []*CommandSpec{root, cmd}
	rest := args[1:]

	if len(cmd.Subcommands) > 0 {
		if len(rest) == 0 {
			writeHelp(stderr, path)
			return 2
		}
		if rest[0] == "-h" || rest[0] == "--help" {
			writeHelp(out, path)
			return 0
		}
		sub := cmd.findSubcommand(rest[0])
		if sub == nil {
			writeHelp(stderr, path)
			fmt.Fprintf(stderr, "Error: unknown subcommand %q for %s\n", rest[0], cmd.Name)
			return 2
		}
		path = append(path, sub)
		rest = rest[1:]
	}

	leaf := path[len(path)-1]
	parsed, err := parseCommandArgs(leaf, rest)
	if errors.Is(err, errHelpRequested) {
		writeHelp(out, path)
		return 0
	}
	if err != nil {
		writeHelp(stderr, path)
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}

	var runErr error
	switch cmd.Name {
	case "ir":
		runErr = r.runIR(parsed)
	case "capture":
		runErr = r.runCapture(leaf.Name, parsed)
	case "quality":
		runErr = r.runQuality(parsed)
	case "library":
		runErr = runLibrary(leaf.Name, parsed, out)
	case "completion":
		script, cerr := generateCompletion(leaf.Name, root)
		if cerr != nil {
			runErr = cerr
		} else {
			_, runErr = io.WriteString(out, script)
		}
	}

	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(stderr, "Error: %v\n", runErr)
		if cmd.Name == "library" {
			return 2
		}
		return 1
	}
	return 0
}

func main() {
	os.Exit(defaultRunner().run(os.Args[1:], os.Stdout, os.Stderr))
}
