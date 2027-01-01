# Performance tests

English · [日本語](PERFORMANCE.ja.md)

The build commands below require the source package.

After installing the [build and full-validation dependencies](INSTALL.md#build-from-source), run `bash tools/check-performance.sh` outside a performance. It builds separately and saves a results archive. For live tests, start PiPedal and use a separate terminal.

## Live tests

Select each chain manually before its test. Use the same interface, 48 kHz and 64 frames for both examples. The collector leaves audio settings unchanged. Use `--sudo-journal` when elevated access is needed to read service logs.

```bash
python3 tools/check-live.py --diagnose --sudo-journal
python3 tools/check-live.py --chain empty --frames 64 --seconds 120 --sudo-journal
python3 tools/check-live.py --chain resomatcha-nam-cab --frames 64 --seconds 1800 --sudo-journal
python3 tools/compare-live.py live-results-*.tar.gz
```

Start with an empty board, then use ResoMatcha, NAM and a cabinet. Record the NAM model, the screen or command showing cumulative XRuns, both counts, audible glitches and completed preset switches. Leave unknowns blank. Note switch times to correlate them with CPU peaks.

## Read the results

Each archive contains report.json and samples.csv. CPU covers all pipedald threads over roughly five seconds. One core equals 100%. Audio restarts invalidate counter comparisons. Zero logged recoveries alone cannot rule out XRuns. Review local paths before sharing.

## Profile switching

Run after a Release build. No installation is required. Use fresh output paths.

```bash
RESOMATCHA_WORKER_TIMING=1 build/resomatcha-qualification-host build/ResoMatcha.lv2/resomatcha.so 24 > host.csv 2> worker.csv
```

Each 48 kHz run uses a fresh instance at 32, 64 or 128 frames and alternates two synthetic profiles in Reference mode. One target is prepared before the loop. In worker.csv, switch 1 prepares the other target and subsequent switches revisit both. wall_us and cpu_us measure elapsed and thread CPU time in microseconds. The benchmark excludes physical audio I/O and NAM. host.csv measures callbacks separately.

Each instance keeps four recently prepared filters and their frequency responses. New combinations require preparation. File checks still run on reuse, so timing depends on profile size and storage.
