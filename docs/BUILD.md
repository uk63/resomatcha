# Building from source

English · [日本語](BUILD.ja.md)

On Debian 13 and Raspberry Pi OS 13, prefer installing the prebuilt `.deb` packages ([Installation and updates](INSTALL.md)) or building them locally in [Build Debian packages locally](#build-debian-packages-locally) so `apt` and `dpkg` manage updates and removal. Use the CMake paths below on Debian 12 or earlier, other Linux distributions, or custom prefixes.

`cmake --install` never creates system accounts, modifies `/etc/sudoers.d`, starts systemd services, or changes PiPedal configuration. By default (`RESOMATCHA_INSTALL_PIPEDAL_HELPER=OFF`), `cmake --install` omits the privileged `PiPedal` audio control helper unless `--component PiPedal` is explicitly specified.

## Get the source

Verify and extract the source archive, then enter the extracted source directory. All commands below assume your current directory is `resomatcha` unless noted otherwise.

```sh
sha256sum --ignore-missing -c resomatcha-v1.0.0-SHA256SUMS.txt && \
unzip resomatcha-v1.0.0-source.zip && \
cd resomatcha
```

## Prerequisites

### Normal build and development tests (no Python required)

- **All builds (LV2 plugin and internal C++ DSP):** C++20 compiler, CMake 3.21+, OpenSSL (`libssl-dev`), LV2 SDK (`lv2-dev`), `pkgconf`.
- **Public CLI (`resomatcha`) and Studio (`resomatcha-studio`):** Go 1.27.5+.
- **Python is not required** to build, install, run, or execute normal development tests.

```sh
sudo apt install build-essential cmake libssl-dev lv2-dev pkgconf
```

Debian 13 (`apt`) ships Go 1.24, which is older than the required Go 1.27.5+. Install the [official Go 1.27.5+ tarball](https://go.dev/dl/) offline (for example under `/usr/local/go` with `/usr/local/go/bin` on `PATH`), or pass `-DGO_EXECUTABLE=/path/to/go` (`GO_EXECUTABLE=/path/to/go` for `.deb` builds). Offline builds set `GOTOOLCHAIN=local`.

### Local Debian packaging dependencies

```sh
sudo apt install build-essential cmake debhelper dpkg-dev lintian libssl-dev lv2-dev pkgconf
```

### Full validation dependencies (optional, formal verification only)

See [Device testing](QUALIFICATION.md) for formal qualification.

```sh
sudo apt install python3 python3-rdflib python3-scipy binutils lilv-utils
```

## Installation layout

| Location | Owner | Typical use |
|---|---|---|
| `$HOME/.local` and `$HOME/.lv2` | Current user (no `sudo`) | Personal DAW, personal CLI, manual Studio without systemd |
| `/usr/local` | `root` (`sudo`) | System-wide LV2/CLI (visible to PiPedal) and manual `/usr/local` systemd service |
| `/usr` | `dpkg` / `apt` | Debian packages (see [Installation and updates](INSTALL.md)) |

Use a dedicated build directory per configuration (`build-lv2`, `build-lv2-sys`, `build-cli`, `build-studio`, `build-service`, `build`) so cached CMake options never mix between builds.

## LV2 plugin only

Requires no Go, Python, Studio, PiPedal, or systemd. Avoid installing duplicate copies of `urn:resomatcha:lv2` across `~/.lv2`, `/usr/local/lib/lv2`, and `/usr/lib/lv2`.

### Personal DAW (`$HOME/.lv2`)

```sh
cmake -S . -B build-lv2 -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=OFF \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_LV2_DIR="$HOME/.lv2" && \
cmake --build build-lv2 --target resomatcha -j2 && \
cmake --install build-lv2 --component LV2
```

### System-wide or separate-user hosts (`/usr/local/lib/lv2`, including PiPedal)

Configure and build first:

```sh
cmake -S . -B build-lv2-sys -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DCMAKE_INSTALL_PREFIX=/usr/local -DRESOMATCHA_LV2_DIR=lib/lv2 \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=OFF \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON && \
cmake --build build-lv2-sys --target resomatcha -j2
```

Install without PiPedal (close LV2 hosts first):

```sh
sudo cmake --install build-lv2-sys --component LV2
```

Install on PiPedal hosts (stops `pipedald` only after the build succeeds; if install fails after stopping, resolve the error and run `sudo systemctl start pipedald && systemctl is-active pipedald`):

```sh
sudo systemctl stop pipedald && \
sudo cmake --install build-lv2-sys --component LV2 && \
sudo systemctl start pipedald && systemctl is-active pipedald
```

Verify LV2 discovery (install `lilv-utils` if `lv2info` is absent):

```sh
lv2ls | grep -x 'urn:resomatcha:lv2'
lv2info urn:resomatcha:lv2
```

## CLI tools only

Builds `resomatcha`, internal `resomatcha-dsp` (under `libexec/resomatcha`), and static Bash/Zsh/Fish completions.

```sh
cmake -S . -B build-cli -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=ON && \
cmake --build build-cli -j2
```

### Personal install (`$HOME/.local`)

```sh
cmake --install build-cli --component CLI --prefix "$HOME/.local"
```

Verify the personal CLI install:

```sh
(
  set -e
  tmpdir=$(mktemp -d)
  trap 'rm -rf "$tmpdir"' EXIT
  "$HOME/.local/bin/resomatcha" --version
  "$HOME/.local/bin/resomatcha" library inspect examples/flat.gtprofile
  "$HOME/.local/bin/resomatcha" ir examples/flat.gtprofile examples/synthetic-resonance.gtprofile \
    -o "$tmpdir/test.wav" --algorithm enhanced --rate 48000 --gain-safety reject --max-correction 12
)
```

### System-wide install (`/usr/local`)

```sh
sudo cmake --install build-cli --component CLI --prefix /usr/local
```

Verify the system-wide CLI install:

```sh
(
  set -e
  tmpdir=$(mktemp -d)
  trap 'rm -rf "$tmpdir"' EXIT
  /usr/local/bin/resomatcha --version
  /usr/local/bin/resomatcha library inspect examples/flat.gtprofile
  /usr/local/bin/resomatcha ir examples/flat.gtprofile examples/synthetic-resonance.gtprofile \
    -o "$tmpdir/test.wav" --algorithm enhanced --rate 48000 --gain-safety reject --max-correction 12
)
```

### Enable shell completions (optional)

Bash (`~/.bashrc`):

```sh
source <(resomatcha completion bash)
```

Zsh (`~/.zshrc`):

```sh
source <(resomatcha completion zsh)
```

Fish (`~/.config/fish/completions/resomatcha.fish`):

```sh
resomatcha completion fish > ~/.config/fish/completions/resomatcha.fish
```

## Studio manual launch

Studio requires `resomatcha-dsp` from the `CLI` component in the **same** prefix (the two components share no files). No systemd, sudoers, or PiPedal setup is required.

```sh
cmake -S . -B build-studio -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=ON -DRESOMATCHA_BUILD_CLI=ON && \
cmake --build build-studio -j2 && \
cmake --install build-studio --component CLI --prefix "$HOME/.local" && \
cmake --install build-studio --component Studio --prefix "$HOME/.local" && \
mkdir -p "$HOME/ResoMatcha" && \
"$HOME/.local/bin/resomatcha-studio" --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

Open http://127.0.0.1:8085/ (or verify with `curl -fsS http://127.0.0.1:8085/api/health`). Omitting `--host` binds `0.0.0.0:8085` (no authentication—use only on a trusted LAN). With no `--build-dir`, `--repo-dir` locates `build/resomatcha-dsp`. `RESOMATCHA_PIPEDAL_INTEGRATION=0` disables integration even with an explicit `RESOMATCHA_AUDIO_CTL`. Otherwise Studio uses that explicit path directly. Without it, setting integration to `1` includes `tools/resomatcha-audio-ctl` under `--repo-dir` in the search. Leaving integration unset checks only the installed `../libexec/resomatcha/resomatcha-audio-ctl` and enables standalone mode if absent. See the [Studio guide](../studio/README.md) for usage.

## Studio systemd service and optional PiPedal integration

Use this `/usr/local` service path only when not using `.deb` packages. The source-tree helper `deploy/studio-service.sh` reuses the repository's systemd, tmpfiles, `studio.conf`, and sudoers templates, refuses mixing with `.deb` service packages or active recordings (`paused.json`), preserves existing `/etc/resomatcha/studio.conf` and administrator-edited sudoers, and validates sudoers with `visudo` with rollback on failure. It is not installed into `/usr/local/bin`.

### Standalone Studio service (`/usr/local`)

```sh
cmake -S . -B build-service \
  -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_INSTALL_PREFIX=/usr/local \
  -DCMAKE_INSTALL_LIBEXECDIR=libexec/resomatcha \
  -DRESOMATCHA_LV2_DIR=lib/lv2 \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON \
  -DBUILD_TESTING=OFF && \
cmake --build build-service -j2 && \
sudo cmake --install build-service --component CLI && \
sudo cmake --install build-service --component Studio && \
sudo bash deploy/studio-service.sh install && \
sudo systemctl enable --now resomatcha-studio
```

Verify the service (`curl -fsS http://127.0.0.1:8085/api/health`, `systemctl status resomatcha-studio`, `journalctl -u resomatcha-studio -n 30 --no-pager`). Edit `/etc/resomatcha/studio.conf` to customize host, port, library path, or ALSA defaults, then run `sudo systemctl restart resomatcha-studio` when idle.

### Optional PiPedal integration

Requires an existing PiPedal installation (`pipedal_d` group, `/var/pipedal/audio_uploads`, `sudo`, `arecord`, `visudo`). Do not pass `--prefix` when installing `--component PiPedal`.

```sh
sudo cmake --install build-service --component PiPedal && \
sudo bash deploy/studio-service.sh enable-pipedal && \
sudo systemctl restart resomatcha-studio
```

### Disable PiPedal integration or remove the manual service

Return to standalone Studio service (revokes unmodified manual sudoers, drop-in, and tmpfiles while preserving administrator edits and profiles):

```sh
sudo bash deploy/studio-service.sh disable-pipedal
```

Stop, disable, and remove unmodified manual service and sudoers configuration (keeps `studio.conf`, edited files, profiles, account, and binaries):

```sh
sudo bash deploy/studio-service.sh uninstall
```

## Build Debian packages locally

On Debian 13 or Raspberry Pi OS 13, building `.deb` packages locally and installing with `apt` is the recommended path. No Python is required and Go runs offline (`GOTOOLCHAIN=local`, `GOPROXY=off`).

```sh
bash tools/build-deb.sh --output dist/deb --source && \
bash tests/verify-deb.sh --deb-dir dist/deb
```

Install the packages you need directly from `dist/deb` (for formal qualified release packages, see [Device testing](QUALIFICATION.md)).

Studio standalone (without LV2 or PiPedal):

```sh
arch=$(dpkg --print-architecture) && \
sudo apt install "./dist/deb/resomatcha-tools_1.0.0-1_${arch}.deb" \
                 "./dist/deb/resomatcha-studio_1.0.0-1_${arch}.deb"
```

Full 4-package install with PiPedal integration (stops `pipedald` first, then starts and verifies it; if `apt install` fails after stopping, resolve the error and run `sudo systemctl start pipedald && systemctl is-active pipedald`):

```sh
sudo systemctl stop pipedald && \
sudo apt install ./dist/deb/resomatcha-*.deb && \
sudo systemctl start pipedald && systemctl is-active pipedald
```

See [Installation and updates](INSTALL.md) for service management, updates, and removal of `.deb` packages.

## Update and uninstall source installs

### Update standalone Studio service (`/usr/local`)

Build first so a build failure never stops a running service, then run the pre-flight check (which refuses if recording or recovery is pending) and chain the stop, install, service sync, and start with `&&`:

```sh
cmake --build build-service -j2 && \
sudo bash deploy/studio-service.sh check && \
sudo systemctl stop resomatcha-studio && \
sudo cmake --install build-service --component CLI && \
sudo cmake --install build-service --component Studio && \
sudo bash deploy/studio-service.sh install && \
sudo systemctl start resomatcha-studio
```

### Update PiPedal-integrated Studio service (`/usr/local`)

Use `check --pipedal` and also reinstall `--component PiPedal` and re-apply `enable-pipedal` before restarting:

```sh
cmake --build build-service -j2 && \
sudo bash deploy/studio-service.sh check --pipedal && \
sudo systemctl stop resomatcha-studio && \
sudo cmake --install build-service --component CLI && \
sudo cmake --install build-service --component Studio && \
sudo cmake --install build-service --component PiPedal && \
sudo bash deploy/studio-service.sh install && \
sudo bash deploy/studio-service.sh enable-pipedal && \
sudo systemctl start resomatcha-studio
```

If an update fails after stopping the service, inspect the reported error (`journalctl -u resomatcha-studio -n 50 --no-pager` and `sudo visudo -c`), resolve any configuration or permission issue, re-run `sudo bash deploy/studio-service.sh check` (or `check --pipedal`), and then start `resomatcha-studio` again.

### Uninstall source-installed binaries

The source-tree helper `deploy/uninstall.sh` removes only known CMake-installed ResoMatcha files for the chosen prefix and component(s), preserves unknown files inside `ResoMatcha.lv2`, skips `dpkg`-owned files, refuses removing `CLI` alone while `Studio` remains in the same prefix, and checks for active services or pending recovery (`paused.json`) before deleting `/usr/local` binaries.

Preview files and any blocking conditions without modifying anything (`--dry-run`):

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --lv2-dir "$HOME/.lv2" --dry-run
```

Personal install (`$HOME/.local` and `$HOME/.lv2`):

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --lv2-dir "$HOME/.lv2"
```

Preview system-wide `/usr/local` removal first (`--dry-run`):

```sh
sudo bash deploy/uninstall.sh --prefix /usr/local --dry-run
```

System-wide `/usr/local` binaries (run `sudo bash deploy/studio-service.sh uninstall` first if a manual service was configured):

```sh
sudo bash deploy/uninstall.sh --prefix /usr/local
```

Remove a single component (`LV2`, `Studio`, `PiPedal`, or `CLI,Studio` together):

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --component Studio
```

To switch from manual `/usr/local` to `.deb`, finish recording, run `sudo bash deploy/studio-service.sh uninstall` and `sudo bash deploy/uninstall.sh --prefix /usr/local`, then install `.deb` packages via `apt` (your `/etc/resomatcha/studio.conf`, profiles, and compatible `resomatcha` account are preserved).

## Normal development tests (Python-free)

Runs all C++, Go unit/interop, CLI, Studio API, live capture, audio helper, and CMake install tests without Python:

```sh
umask 022 && \
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DRESOMATCHA_REQUIRE_LV2_SDK=ON && \
cmake --build build -j2 && \
ctest --test-dir build --output-on-failure
```

Optional Studio UI tests (Node.js):

```sh
cmake -S . -B build-ui -DCMAKE_BUILD_TYPE=Release -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_UI_TESTS=ON && \
ctest --test-dir build-ui -L UI --output-on-failure
```

For full Python/RDFLib/SciPy numerical validation and real-time qualification, see [Device testing](QUALIFICATION.md).
