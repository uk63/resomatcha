package audio

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	alsaDevRe  = regexp.MustCompile(`^[A-Za-z0-9_:,.-]{1,64}$`)
	alsaCardRe = regexp.MustCompile(`^card\s+(\d+):\s+([^\s\[]+)\s+\[([^\]]+)\],\s+device\s+(\d+):\s+([^\[]+?)(?:\s+\[([^\]]+)\])?\s*$`)
	validFmts  = []string{"S32_LE", "S24_3LE", "S24_LE", "S16_LE", "FLOAT_LE"}
)

// Device describes an ALSA capture hardware device returned by `arecord -l`.
type Device struct {
	ID          string `json:"id"`
	CardIndex   int    `json:"card_index"`
	CardID      string `json:"card_id"`
	CardName    string `json:"card_name"`
	DeviceIndex int    `json:"device_index"`
	DeviceName  string `json:"device_name"`
	Label       string `json:"label"`
}

// AlsaSettings holds validated ALSA capture parameters.
type AlsaSettings struct {
	Device       string `json:"device"`
	Rate         int    `json:"rate"`
	Format       string `json:"format"`
	AlsaChannels int    `json:"alsa_channels"`
	DIChannel    int    `json:"di_channel"`
}

// ListCaptureDevices enumerates ALSA capture devices non-exclusively via `arecord -l`.
func ListCaptureDevices(arecordCmd string) []Device {
	if arecordCmd == "" {
		arecordCmd = "arecord"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, arecordCmd, "-l")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return []Device{}
	}

	devices := make([]Device, 0)
	seen := make(map[string]struct{})
	for _, line := range strings.Split(string(out), "\n") {
		m := alsaCardRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		cardIdx, _ := strconv.Atoi(m[1])
		cardID := strings.TrimSpace(m[2])
		cardName := strings.TrimSpace(m[3])
		devIdx, _ := strconv.Atoi(m[4])
		devName := strings.TrimSpace(m[6])
		if devName == "" {
			devName = strings.TrimSpace(m[5])
		}
		alsaID := "hw:" + cardID
		if devIdx != 0 {
			alsaID = fmt.Sprintf("hw:%s,%d", cardID, devIdx)
		}
		if !alsaDevRe.MatchString(alsaID) {
			continue
		}
		if _, dup := seen[alsaID]; dup {
			continue
		}
		seen[alsaID] = struct{}{}
		desc := cardName
		if devName != "" && devName != cardName {
			desc = fmt.Sprintf("%s (%s)", cardName, devName)
		}
		devices = append(devices, Device{
			ID:          alsaID,
			CardIndex:   cardIdx,
			CardID:      cardID,
			CardName:    cardName,
			DeviceIndex: devIdx,
			DeviceName:  devName,
			Label:       fmt.Sprintf("%s — %s", alsaID, desc),
		})
	}
	return devices
}

// ValidateAlsaSettings checks device name, sample rate, format, and channel counts.
func ValidateAlsaSettings(device string, rate int, format string, alsaChannels, diChannel int) (AlsaSettings, error) {
	dev := strings.TrimSpace(device)
	if dev == "" || strings.HasPrefix(dev, "-") || !alsaDevRe.MatchString(dev) {
		return AlsaSettings{}, fmt.Errorf("invalid ALSA device name: %q", device)
	}
	if rate != 44100 && rate != 48000 {
		return AlsaSettings{}, fmt.Errorf("sample rate must be 44100 or 48000 Hz")
	}
	if !slices.Contains(validFmts, format) {
		return AlsaSettings{}, fmt.Errorf("unsupported ALSA format: %q", format)
	}
	if alsaChannels < 1 || alsaChannels > 16 {
		return AlsaSettings{}, fmt.Errorf("ALSA channel count must be 1..16")
	}
	if diChannel < 1 || diChannel > alsaChannels {
		return AlsaSettings{}, fmt.Errorf("DI channel must be 1..%d", alsaChannels)
	}
	return AlsaSettings{
		Device:       dev,
		Rate:         rate,
		Format:       format,
		AlsaChannels: alsaChannels,
		DIChannel:    diChannel,
	}, nil
}
