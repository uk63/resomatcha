# ResoMatcha Studio

English · [日本語](README.ja.md)

Studio is optional. See [Installation and updates](../docs/INSTALL.md) for Debian `.deb` installation and service setup, or [Building from source](../docs/BUILD.md) for manual source builds and `/usr/local` service setup. For a quick manual launch without systemd, sudoers, or PiPedal:

```sh
mkdir -p "$HOME/ResoMatcha"
resomatcha-studio --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

When running in standalone mode without PiPedal integration, **Library**, **Import Profiles**, **WAV Capture**, **Inspect**, **Export IR**, and profile management (rename, move, delete, merge, pack/restore) remain fully available, and the header hides the PiPedal status badge. PiPedal integration is separate from ALSA capture availability: if `arecord` (and optionally `aplay`) and an accessible ALSA capture device are available with recording permissions, standalone ALSA direct recording works without PiPedal; otherwise, device discovery reports `No ALSA capture devices detected.` and offline WAV Capture remains available.

When PiPedal integration is enabled (for example via `resomatcha-pipedal` or `deploy/studio-service.sh enable-pipedal`), the header displays the PiPedal status (`PiPedal: Active`, `PiPedal: Stopped`, `PiPedal: Paused`, `PiPedal: Unknown`, `PiPedal: Resume Failed`, or `PiPedal: Recovery Error`). If Studio cannot verify PiPedal status or detects an invalid/unresolved recovery marker, it refuses new direct ALSA recordings and level checks until the issue is resolved while keeping Library, Import, Inspect, Export IR, and WAV Capture usable.

The sun indicates light appearance and the moon indicates dark appearance. Studio follows your system by default. Tap to lock the opposite appearance and tap again to resume automatic switching.

## Connect and configure

From the same network, open the PiPedal hostname or IPv4 address on port `8085`, for example http://pipedal.local:8085/.

**Studio has no authentication.** Use it on a trusted LAN and avoid exposing it directly to the internet. It listens on all IPv4 interfaces (`0.0.0.0`) by default. Restrict TCP 8085 to trusted clients because connected users can record audio and manage files.

Edit `/etc/resomatcha/studio.conf` (loaded via systemd `EnvironmentFile`, never executed as shell code) to change the bind address, port, library path, state file, or ALSA defaults. Set `RESOMATCHA_STUDIO_HOST=127.0.0.1` for local access only. Administrator changes in `/etc/resomatcha/studio.conf` are preserved across package upgrades.

After editing `/etc/resomatcha/studio.conf` when no recording is active, restart the service:

```sh
sudo systemctl restart resomatcha-studio.service
```

## Import profiles

Only import profiles you are authorized to use.

1. In **Library → Import Profiles**, choose one or more ResoMatcha `.gtprofile` files (GTP1–4 with an optional GTM1 header) or compatible plain-text XT Guitar or Bass `.txt` files. Select up to 256 files directly or one ZIP for larger collections. Only unencrypted ZIP archives containing supported plain-text profiles are accepted.
2. Choose a role for files without a role folder and select **Preview**. Studio recognizes `Source/` and `Target/` folders, including `Backup/Source/` and `Backup/Target/`. No particular folder layout or index file is required.
3. Review the counts and destinations. Tick the profiles you want and select **Import selected**. Duplicate destinations and existing files are skipped. To keep both, rename the incoming file and try again.

Studio checks file contents and skips cabinet files, settings, executables and invalid profiles. Archives must use Store or Deflate. Encrypted `.zip` files, multi-volume ZIP, ZIP64, non-ZIP containers and extraction of nested archives are unsupported. Limits are 128 MiB each for upload and expanded data, 64 MiB per file and 4,096 ZIP entries. Unsafe paths, links, repeated archive paths, damaged data and excessive compression ratios stop the import. To restore an entire Studio backup to a new folder, use **Restore ZIP**.

The library list hides symbolic links. To prevent incomplete backups, packing stops if the library contains any symbolic link, including a broken one.

## Manage profiles from the command line

Run `resomatcha library inspect example.gtprofile` for a JSON summary. The CLI works on explicit paths with Studio stopped. Studio operations stay within the configured library.

`pack` preserves the profile directory structure and original file contents. Studio **Restore ZIP** and CLI `unpack` both restore these backups to a new directory. Use **Import Profiles** for general ZIP archives.

## Record a profile

1. In Capture, select ALSA Direct and Guided or Classic. Check the device, sample rate, format and DI channel.
2. Play during **Check Input Level (2s)** and avoid clipping. With PiPedal integration enabled and PiPedal active, Studio pauses PiPedal briefly and restarts it afterward.
3. Select **Start Session**. In Guided, adjust **Wait** (1s–10s) and **Note** duration (2s / 3s) as needed, then use **Record 1 Note** or **Start Auto** for each highlighted position and retry as needed.
4. Check the name, role and pickup. Select **Save Profile** (when Studio paused PiPedal for the session, confirm PiPedal resumes). In Library, use **Edit** to rename, move between Source/Target, or delete profiles (renaming, moving, or deleting files may break saved presets or projects that reference them).

## Export an IR from Inspect

Select Source and Target, choose **Generate & Inspect IR**, then select **Export IR** to download the displayed result as a mono 32-bit floating-point WAV at the selected sample rate and original tap count. Generate again after changing any setting. Gain Safety rejection disables export.

The graph and WAV include Mix Mode and Weight. L1 Norm and Peak Tap describe the IR after Gain Safety and before Blend.

## Recording and recovery

Retry selects a position and keeps the last accepted recording until a new one passes. A failed Classic retake also keeps the previous valid recording. Classic requires a 2–80 second WAV with the configured sample rate and channel count.

Run one instance per audio host. Use the same profile directory for manual and systemd launches and leave its `.resomatcha-studio.lock` file in place. If the directories differ, set `RESOMATCHA_STUDIO_LOCK_FILE` to the same absolute path for both. Only trusted users should have write access to the lock directory. The kernel releases the lock when Studio exits.

The service tracks recovery in `/var/lib/resomatcha-studio/paused.json`. Manual runs use `~/.local/state/resomatcha-studio/paused.json`. Never delete the recovery marker while recording. After an abnormal exit, restart Studio using the same launch method and confirm PiPedal resumes.

If the header shows `PiPedal: Unknown`, `PiPedal: Resume Failed`, or `PiPedal: Recovery Error`:
1. Check `systemctl status pipedald`, `journalctl -u pipedald -n 50 --no-pager`, and `journalctl -u resomatcha-studio -n 50 --no-pager` for the root cause. If `pipedald.service` is in a `failed` state, Studio treats it as `PiPedal: Unknown` and refuses direct ALSA capture without automatically resetting it; resolve the underlying issue first, then reset/start `pipedald` manually if appropriate (`sudo systemctl reset-failed pipedald && sudo systemctl start pipedald`).
2. Confirm no recording is running before touching `paused.json`.
3. If `pipedald` is stopped with an unresolved recovery marker, Studio refuses new recordings instead of auto-starting PiPedal on capture; start PiPedal (`sudo systemctl start pipedald && systemctl is-active pipedald`) and restart Studio (`sudo systemctl restart resomatcha-studio`) to clear a valid recovery marker automatically.
4. Only if Studio logs report a corrupted, non-regular, or unreadable marker—and you have confirmed no recording is active and `pipedald` is in the expected state—inspect and remove the broken marker file before restarting Studio.

See the [installation guide](../docs/INSTALL.md) for shared CLI access, recovery, updates and removal.

## API clients

Reload Studio after an upgrade. For requests that change an existing live session, send its `session_id` from the start response in the `X-ResoMatcha-Session` header. A missing or stale ID returns HTTP 409. Refresh the status and confirm the current session before continuing. The ID guards against stale actions and provides no authentication. Only one upload runs at a time. Retry HTTP 429 responses after the current upload finishes.
