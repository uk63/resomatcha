# PiPedal graph refresh (optional)

English · [日本語](README.ja.md)

Use this only if the frequency response graph lags after changing Source or Target. It modifies PiPedal’s web files for all clients. Run from the project root.

## Check compatibility

```sh
python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py check
```

- **PATCHED** — Already applied. No action needed.
- **READY** — File checks passed. Verify the UI after applying.
- **POSSIBLE_NATIVE_SUPPORT** — Check whether the graph already updates correctly. Stop on any error.

## Apply

Apply only after READY, outside performances and package updates. Reload without cache and test both profile selectors.

```sh
sudo python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py apply
python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py check
```

## Restore

Restore before updating PiPedal or if the UI misbehaves. Keep the backups in `/var/backups/resomatcha-plot/`. If no backup matches, restore the web files from the installed PiPedal package.

```sh
sudo python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py restore
```
