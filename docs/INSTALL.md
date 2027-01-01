# Installation and updates

English · [日本語](INSTALL.ja.md)

Choose only the packages you need. Installing `.deb` packages never enables or starts `resomatcha-studio.service` automatically. For Debian 12 or earlier, other Linux distributions, or building from source, see [Building from source](BUILD.md).

| Package | Contents | Runtime dependencies |
|---|---|---|
| `resomatcha-lv2` | `/usr/lib/lv2/ResoMatcha.lv2/` (`resomatcha.so`, `manifest.ttl`, `plugin.ttl`) | C++ runtime and OpenSSL `libcrypto` only (no Studio, CLI, Go, Python, PiPedal, or systemd) |
| `resomatcha-tools` | `/usr/bin/resomatcha`, `/usr/libexec/resomatcha/resomatcha-dsp`, Bash/Zsh/Fish completions | C++ runtime only (no LV2, Studio, PiPedal, Python, or shell packages required) |
| `resomatcha-studio` | `/usr/bin/resomatcha-studio`, `/usr/lib/systemd/system/resomatcha-studio.service`, `/usr/lib/tmpfiles.d/resomatcha-studio.conf`, `/etc/resomatcha/studio.conf`, dedicated `resomatcha` system account | `resomatcha-tools` of the exact same version and `adduser` (no LV2, PiPedal, `sudo`, `alsa-utils`, or Python) |
| `resomatcha-pipedal` | `/usr/libexec/resomatcha/resomatcha-audio-ctl`, systemd drop-in (`10-pipedal.conf`), `tmpfiles.d` shared directory config, managed `/etc/sudoers.d/resomatcha-studio` | `resomatcha-studio` of the exact same version, `sudo`, `alsa-utils` (works with packaged `pipedal` or manually installed PiPedal providing `pipedal_d` and `/var/pipedal/audio_uploads`; no LV2 or Python) |

## Verify downloads

Check your architecture (`arm64` for `aarch64`, `amd64` for `x86_64`). Prebuilt `.deb` packages target Debian 13 (Trixie) and compatible Raspberry Pi OS 13 systems.

```sh
arch=$(dpkg --print-architecture)
echo "Architecture: $arch"
```

Before installing, verify provenance with GitHub CLI and check SHA-256 checksums against `resomatcha-v1.0.0-SHA256SUMS.txt`. Stop if verification fails.

**Full-install archive:**

```sh
repo=uk63/resomatcha
arch=$(dpkg --print-architecture)
gh attestation verify "resomatcha-v1.0.0-debian13-${arch}.tar.gz" --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/validation.yml" --source-ref refs/tags/v1.0.0
sha256sum --ignore-missing -c resomatcha-v1.0.0-SHA256SUMS.txt
```

**Individual `.deb` download** (for example `resomatcha-lv2`):

```sh
repo=uk63/resomatcha
arch=$(dpkg --print-architecture)
deb="resomatcha-lv2_1.0.0-1_${arch}.deb"
gh attestation verify "$deb" --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/validation.yml" --source-ref refs/tags/v1.0.0
grep -F "  ${deb}" resomatcha-v1.0.0-SHA256SUMS.txt | sha256sum -c -
```

Keep the previous release's `.deb` files for rollback.

## Install Debian packages

### LV2 alone

Close LV2 hosts before installing or replacing the plugin. On PiPedal hosts, stop `pipedald` before installing and start it again afterward (users without PiPedal skip the `pipedald` lines).

```sh
arch=$(dpkg --print-architecture)
# On PiPedal hosts only: sudo systemctl stop pipedald
sudo apt install "./resomatcha-lv2_1.0.0-1_${arch}.deb"
# On PiPedal hosts only: sudo systemctl start pipedald && systemctl is-active pipedald
```

Verify discovery with Lilv if `lilv-utils` is installed:

```sh
lv2ls | grep -x 'urn:resomatcha:lv2'
lv2info urn:resomatcha:lv2
```

### CLI tools alone

```sh
arch=$(dpkg --print-architecture)
sudo apt install "./resomatcha-tools_1.0.0-1_${arch}.deb"
resomatcha --version
resomatcha --help
resomatcha ir --help
resomatcha capture --help
resomatcha quality --help
resomatcha library --help
```

Static Bash (`/usr/share/bash-completion/completions/resomatcha`), Zsh (`/usr/share/zsh/vendor-completions/_resomatcha`), and Fish (`/usr/share/fish/vendor_completions.d/resomatcha.fish`) completions are installed automatically without requiring any shell package as a dependency. You can also emit them directly with `resomatcha completion bash`, `resomatcha completion zsh`, or `resomatcha completion fish`.

### Studio alone (standalone, without PiPedal)

Install `resomatcha-tools` and `resomatcha-studio` for standalone profile management, WAV capture, inspection, and IR export without LV2, PiPedal, `sudo`, or `alsa-utils`:

```sh
arch=$(dpkg --print-architecture)
sudo apt install "./resomatcha-tools_1.0.0-1_${arch}.deb" "./resomatcha-studio_1.0.0-1_${arch}.deb"
```

Installing `resomatcha-studio` creates the locked non-login system account `resomatcha` (`Group=resomatcha`, home `/nonexistent`, not in `sudo`) via Debian's `adduser --system`, refusing to alter any unrelated pre-existing account. The service remains disabled until you enable it:

```sh
sudo systemctl enable --now resomatcha-studio
systemctl status resomatcha-studio
journalctl -u resomatcha-studio -n 30 --no-pager
curl -fsS http://127.0.0.1:8085/api/health
```

Or launch manually as a regular user without systemd and open http://127.0.0.1:8085/:

```sh
mkdir -p "$HOME/ResoMatcha"
resomatcha-studio --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

### Full installation with PiPedal integration (LV2 + CLI + Studio + PiPedal)

The full-install archive contains all four packages (`resomatcha-lv2`, `resomatcha-tools`, `resomatcha-studio`, and `resomatcha-pipedal`).

> **Direct recording permissions:** Installing `resomatcha-pipedal` grants direct ALSA recording permissions (`sudo`, `alsa-utils`, `SupplementaryGroups=pipedal_d audio`, and a restricted `/etc/sudoers.d/resomatcha-studio` rule) and requires an existing PiPedal installation providing the `pipedal_d` group and `/var/pipedal/audio_uploads`. It works with both packaged `pipedal` and manually installed PiPedal.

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

You can also install `resomatcha-tools`, `resomatcha-studio`, and `resomatcha-pipedal` without `resomatcha-lv2`, or add/remove `resomatcha-pipedal` independently at any time.

## Service management and configuration

Studio has **no authentication**. Restrict TCP `8085` to trusted LAN clients and never expose it directly to the internet.

```sh
sudo systemctl enable --now resomatcha-studio
sudo systemctl disable --now resomatcha-studio
sudo systemctl restart resomatcha-studio
systemctl status resomatcha-studio
journalctl -u resomatcha-studio
curl -fsS http://127.0.0.1:8085/api/health
```

Edit `/etc/resomatcha/studio.conf` (loaded via systemd `EnvironmentFile`, parsed as `KEY=VALUE`, never executed as shell code) to customize bind address (`RESOMATCHA_STUDIO_HOST=127.0.0.1` for local-only), port, library path, state file, or ALSA defaults (`RESOMATCHA_ALSA_*`). Restart `resomatcha-studio` when no recording is active.

When `resomatcha-pipedal` is installed, it adds:
- `/usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf`: `After=pipedald.service`, `SupplementaryGroups=pipedal_d audio` (service-scoped—the `resomatcha` account itself is not permanently added to those groups), `UMask=0002`, `RESOMATCHA_PIPEDAL_INTEGRATION=1`, and default `RESOMATCHA_LIBRARY_DIR=/var/pipedal/audio_uploads/ResoMatcha` (re-reading `/etc/resomatcha/studio.conf` afterward so explicit administrator settings always win)
- `/usr/lib/tmpfiles.d/resomatcha-pipedal.conf`: non-recursively ensures `/var/pipedal/audio_uploads/ResoMatcha`, `Source`, and `Target` have mode `2775` and group `pipedal_d`
- `/usr/libexec/resomatcha/resomatcha-audio-ctl` and `/etc/sudoers.d/resomatcha-studio` (`root:root`, `0440`, `visudo`-verified, `NOSETENV`), permitting only `stop` and `start` of `pipedald`

Removing `resomatcha-pipedal` (`sudo apt remove resomatcha-pipedal`) immediately revokes an unmodified package-installed `/etc/sudoers.d/resomatcha-studio`, removes the drop-in and helper, and restarts an active Studio service back into standalone mode without `pipedal_d`/`audio` privileges. Local administrator edits to `/etc/sudoers.d/resomatcha-studio` (tracked by SHA-256) are preserved across upgrades and left for administrator review on removal.

## Manage profiles and switching libraries

- **Standalone default:** `/var/lib/resomatcha-studio/profiles` (private to `resomatcha:resomatcha`, `UMask=0027`).
- **PiPedal integration default:** `/var/pipedal/audio_uploads/ResoMatcha` (group `pipedal_d`, directory `2775` setgid, shared profiles `0660`, shared lock file `0640`).
- **Private CLI outputs** outside shared libraries default to `0600`. To opt into a custom shared location, set `RESOMATCHA_SHARED_LIBRARY_DIR` to an existing absolute setgid directory with group write access.

Adding or removing `resomatcha-pipedal` never moves, overwrites, or deletes existing profiles in either directory. To migrate profiles explicitly or pin a specific folder, either set `RESOMATCHA_LIBRARY_DIR` in `/etc/resomatcha/studio.conf` and restart `resomatcha-studio`, or use `resomatcha library pack` / `unpack`.

Manage the PiPedal shared library from the command line using group `pipedal_d`:

```sh
lib=/var/pipedal/audio_uploads/ResoMatcha
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library add /tmp/input.gtprofile "$lib" --role Source --name Guitar
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library pack "$lib" "$lib/backup.zip"
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library unpack "$lib/backup.zip" "$lib/Restored"
```

Keep an independent backup outside the library and avoid concurrent edits.

## Update, recovery, rollback, and removal

Finish any recording before upgrading, downgrading, or removing packages. On PiPedal hosts, also confirm `pipedald` is active (`systemctl is-active pipedald`). Maintainer scripts refuse to replace or remove `resomatcha-tools`, `resomatcha-studio`, or `resomatcha-pipedal` while an unresolved recovery marker (`paused.json`) exists, so audio recovery permissions are never lost mid-recording.

```sh
# Upgrade or reinstall from a new archive (preserves /etc/resomatcha/studio.conf and service state)
# On PiPedal hosts when updating resomatcha-lv2: stop pipedald first and start it afterward
sudo apt install ./resomatcha-*.deb
```

If an upgrade is interrupted, resolve the cause and finish configuration with `sudo dpkg --configure -a`. Do not rely on automatic rollback; to revert to a previous release, finish recording and install the previous `.deb` packages:

```sh
sudo apt install --allow-downgrades ./previous/resomatcha-*.deb
```

Never delete `/var/lib/resomatcha-studio/paused.json` while recording. If PiPedal remains stopped after an abnormal Studio termination, leave `/var/lib/resomatcha-studio/paused.json` intact, check `systemctl status pipedald`, `journalctl -u pipedald -n 50 --no-pager`, and `journalctl -u resomatcha-studio -n 50 --no-pager`, and restart Studio (`sudo systemctl restart resomatcha-studio`)—or start PiPedal (`sudo systemctl start pipedald && systemctl is-active pipedald`) and restart Studio—to confirm recovery. If `pipedald.service` is in a `failed` state, Studio reports `PiPedal: Unknown` and refuses direct ALSA capture without automatically running `systemctl reset-failed`; diagnose and fix the cause first, then reset/start `pipedald` manually if needed. If Studio reports `PiPedal: Recovery Error` due to a corrupted or unreadable marker, confirm no recording is running and `pipedald` is in the expected state before inspecting and removing the broken file and restarting Studio.

To disable the service or remove packages:

```sh
# Disable and stop the service (keeps /etc/resomatcha/studio.conf and profiles)
sudo systemctl disable --now resomatcha-studio

# Remove PiPedal integration only (revokes unmodified package sudoers and audio/pipedal_d groups immediately)
sudo apt remove resomatcha-pipedal

# Remove all packages (keeps /etc/resomatcha/studio.conf, account, state, and profiles)
sudo apt remove resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2

# Purge package configuration (removes /etc/resomatcha/studio.conf;
# still preserves profiles, recordings, backups, state directory, and account)
sudo apt purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
```
