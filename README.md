# ResoMatcha

*Tone Matching for Guitar & Bass*

1.0.0 · English · [日本語](README.ja.md)

ResoMatcha is a mono LV2 plugin for guitar and bass. It uses two instrument profiles to match the tone of a dry input to a target. Studio records profiles and manages your library.

[Install `.deb` packages](docs/INSTALL.md) · [Build from source](docs/BUILD.md) · [Studio](studio/README.md) · [Qualification](docs/QUALIFICATION.md) · [Release notes](CHANGELOG.md)

## Quick start

Choose only the components you need: LV2 plugin (`resomatcha-lv2`), CLI tools (`resomatcha-tools`), Studio web UI (`resomatcha-studio`), and optional PiPedal direct-recording integration (`resomatcha-pipedal`). On Debian 13 and Raspberry Pi OS 13, install `.deb` packages via `apt` (no Python, Go, or CMake required). On Debian 12 or other Linux distributions, [build from source](docs/BUILD.md).

Check your architecture with `arch=$(dpkg --print-architecture)` (`arm64` for `aarch64`, `amd64` for `x86_64`) and verify downloads first (see [Verify downloads](docs/INSTALL.md#verify-downloads)).

### LV2 plugin only

Installs `/usr/lib/lv2/ResoMatcha.lv2/` without Studio, CLI, PiPedal, Go, Python, or systemd dependencies. Close LV2 hosts first (on PiPedal hosts, stop `pipedald` before installing and start it again afterward).

```sh
arch=$(dpkg --print-architecture)
sudo apt install "./resomatcha-lv2_1.0.0-1_${arch}.deb"
```

### Full installation with PiPedal integration

Contains all four packages (`resomatcha-lv2`, `resomatcha-tools`, `resomatcha-studio`, and optional `resomatcha-pipedal`). Installing `resomatcha-pipedal` requires an existing PiPedal installation (`pipedal_d` and `/var/pipedal/audio_uploads`) and grants restricted direct-recording permissions (`sudo`, `alsa-utils`, `SupplementaryGroups=pipedal_d audio`, `/etc/sudoers.d/resomatcha-studio`). To omit PiPedal integration, install only the packages you need instead of `./resomatcha-*.deb`.

```sh
arch=$(dpkg --print-architecture)
tar -xzf "resomatcha-v1.0.0-debian13-${arch}.tar.gz"
cd "resomatcha-v1.0.0-debian13-${arch}"
sha256sum -c SHA256SUMS
sudo systemctl stop pipedald
sudo apt install ./resomatcha-*.deb
sudo systemctl start pipedald && systemctl is-active pipedald
sudo systemctl enable --now resomatcha-studio
```

Studio has **no authentication**—use it only on a trusted LAN and edit `/etc/resomatcha/studio.conf` to customize host, port, library, or ALSA settings.

### Guides by goal

- **CLI-only, standalone Studio, verification, updates, removal:** [Installation and updates](docs/INSTALL.md)
- **Build from source (LV2 without Go, CLI, manual Studio, local `.deb`, advanced `/usr/local` service):** [Building from source](docs/BUILD.md)
- **Studio web UI, recording, import, Export IR:** [Studio guide](studio/README.md)
- **Formal qualification and real-time testing:** [Device testing](docs/QUALIFICATION.md)

## First session

1. Place ResoMatcha before the amp and cabinet. Use mono DI at 44.1 or 48 kHz and start at low volume.
2. Select your instrument under Source and the desired sound under Target. Use `.gtprofile` or compatible plain-text XT files. With only one profile, the filter passes the signal unchanged.
3. Start with Enhanced, 12 dB maximum correction and Gain Safety set to Reject. Leave Profile Gain, Regularized and Confidence Matching off.
4. Wait for **Ready** before saving. On error the previous valid filter stays active. Saved presets depend on both file paths and contents. Keep the original files.

## Studio

Open http://pipedal.local:8085/ on your trusted LAN. See the [Studio guide](studio/README.md).

Import ResoMatcha profiles, compatible plain-text XT profiles, or ZIP archives containing supported profiles. Open **Library → Import Profiles → Preview**, check the destinations, tick the profiles you want and select **Import selected**. See [formats and limits](studio/README.md#import-profiles).

## Instrument presets

Classic accepts up to 36 notes. Use Guided for 42 or 45 positions. Experimental Reference capture requires Classic, standard six-string tuning, 48 kHz and noise filtering off. Use Enhanced for native bass captures.

| ID | Preset | CLI name | Open strings | Guided positions | Grid start |
|---|---|---|---|---:|---:|
| 0 | Guitar 6 Standard | `guitar-6` | E2 A2 D3 G3 B3 E4 | 36 (6 x 6) | 83 Hz |
| 1 | Guitar 6 Half Step Down | `guitar-6-half-down` | Eb2 Ab2 Db3 Gb3 Bb3 Eb4 | 36 | 65 Hz |
| 2 | Guitar 6 Drop D | `guitar-6-drop-d` | D2 A2 D3 G3 B3 E4 | 36 | 65 Hz |
| 3 | Guitar 7 Standard | `guitar-7` | B1 E2 A2 D3 G3 B3 E4 | 42 (7 x 6) | 50 Hz |
| 4 | Guitar 7 Half Step Down | `guitar-7-half-down` | Bb1 Eb2 Ab2 Db3 Gb3 Bb3 Eb4 | 42 | 50 Hz |
| 5 | Bass 4 Standard | `bass-4` | E1 A1 D2 G2 | 36 (4 x 9) | 30 Hz |
| 6 | Bass 4 Half Step Down | `bass-4-half-down` | Eb1 Ab1 Db2 Gb2 | 36 | 30 Hz |
| 7 | Bass 5 Standard | `bass-5` | B0 E1 A1 D2 G2 | 45 (5 x 9) | 20 Hz |
| 8 | Bass 5 Half Step Down | `bass-5-half-down` | Bb0 Eb1 Ab1 Db2 Gb2 | 45 | 20 Hz |
| 9 | Bass 4 Drop D | `bass-4-drop-d` | D1 A1 D2 G2 | 36 | 30 Hz |
| 10 | Guitar 6 Drop C# | `guitar-6-drop-c-sharp` | C#2 G#2 C#3 F#3 A#3 D#4 | 36 | 65 Hz |
| 11 | Bass 4 Drop C# | `bass-4-drop-c-sharp` | C#1 G#1 C#2 F#2 | 36 (4 x 9) | 20 Hz |

Drop C# lowers every string of Drop D by one semitone. The lowest note is C#2 (69.30 Hz) on six-string guitar and C#1 (34.65 Hz) on four-string bass.

## Command line

Install `resomatcha-tools` to put `resomatcha` in `/usr/bin` along with Bash, Zsh, and Fish tab completions (from a source build, invoke `build/resomatcha`). For Guided capture, use Bash and supply one 2–3 second WAV per note, starting on the lowest string and moving from open to fretted positions. Use a fresh output path each time.

```sh
resomatcha --help
resomatcha capture classic source.wav -o source.gtprofile --instrument guitar-6 --pickup bridge
resomatcha capture classic source.wav -o reference.gtprofile --reference
resomatcha capture guided -o source-guided.gtprofile --instrument guitar-6 --pickup bridge take-{01..36}.wav
resomatcha capture guided -o drop-cs.gtprofile --instrument guitar-6-drop-c-sharp --pickup bridge take-{01..36}.wav
resomatcha capture guided -o bass-drop-cs.gtprofile --instrument bass-4-drop-c-sharp --noise 18 take-{01..36}.wav
resomatcha capture guided -o bass.gtprofile --instrument bass-5-half-down --noise 18 take-{01..45}.wav
resomatcha capture classic target-stereo.wav -o target.gtprofile --channel 2
```

### Library and quality checks

```sh
resomatcha library add source.gtprofile ./library --role Source --name "My guitar"
resomatcha library pack ./library ./backup.zip
resomatcha library unpack ./backup.zip ./restored-library
resomatcha library inspect example.gtprofile
resomatcha quality source-guided.gtprofile > quality.csv
```

### IR export

In Studio, generate an impulse response in Inspect and select **Export IR** to download a mono 32-bit floating-point WAV file.

From the command line, specify named options such as `--algorithm`, `--rate`, `--weight` (Spectral Morph percentage `0..100`, not linear Blend), `--regularization-floor` (`-60..-20` dB), `--gain-safety`, and `--max-correction` (`3..24` dB). Reserve `--gain-safety raw` for offline tests.

```sh
resomatcha ir source.gtprofile target.gtprofile -o out.wav
resomatcha ir source.gtprofile target.gtprofile \
  --output out.wav \
  --algorithm regularized \
  --rate 48000 \
  --weight 75 \
  --gain-safety trim
```

### Shell completions

Debian package installs place completions automatically for Bash, Zsh, and Fish. To print them manually:

```sh
resomatcha completion bash
resomatcha completion zsh
resomatcha completion fish
```

## Further reading

- [Optional PiPedal graph fix](optional/pipedal-plot-fix/README.md)
- [Performance](docs/PERFORMANCE.md) · [Testing and rollback](docs/QUALIFICATION.md) · [DI recording tests](docs/REAL_DI_VALIDATION.md)

ResoMatcha is an independent, unaffiliated project. Third-party products are mentioned only to explain compatibility. We distribute no third-party firmware, factory profiles or impulse responses. Only import profiles you are authorized to use.

[MIT License](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES)
