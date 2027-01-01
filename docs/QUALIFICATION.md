# Device testing

English · [日本語](QUALIFICATION.ja.md)

The build commands below require the source package.

Install the [build and full-validation dependencies](BUILD.md#prerequisites) and use a clean build directory. Choose a new output directory for each run.

### Development and device-performance verification build

Use a plain CMake Release build for general Linux testing, numerical validation, and device-performance checks when you are not generating formal Debian release packages:

```sh
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_FULL_VALIDATION=ON
cmake --build build -j2
python3 tools/qualify.py --build build --output qualification
```

### Formal Debian 13 release qualification build

Formal Debian release packaging verifies that the compiled ELF code/data sections (`SHF_ALLOC`) inside the `.deb` packages match the qualified binaries. Because `debian/rules` applies Debian hardening and reproducible build flags via `dpkg-buildflags`, a plain CMake Release build will intentionally fail formal `.deb` ELF matching.

When qualifying binaries for formal Debian 13 `.deb` release packaging, configure with the shared helper script `tools/configure-debian-qual.sh` (requires `dpkg-dev` and Go 1.27.5+ offline via `PATH`, `/usr/local/go/bin/go`, or `--go /path/to/go`):

```sh
bash tools/configure-debian-qual.sh --build build-deb-qual
cmake --build build-deb-qual -j2
python3 tools/qualify.py --build build-deb-qual --output qualification-deb
```

Normal development tests (`-DRESOMATCHA_FULL_VALIDATION=OFF`, the default) run all C++, Go unit/interop, CLI, Studio API, live capture, audio helper, and install tests without Python. Run `ctest --test-dir build -L Library --output-on-failure` for the Library suite or `-L Integration` for the Go integration suite. Formal qualification requires `-DRESOMATCHA_FULL_VALIDATION=ON`, which adds independent Python/NumPy/SciPy numerical tests, RDFLib metadata checks, and packaging verification, and fails explicitly if any dependency or test is missing. It rejects missing required tests and incomplete execution of registered tests.

Review report.json, command logs, rt.csv, rt_extended.csv and host_rt.csv. PASS covers automated checks only. Check over_budget against the block duration (frames divided by sample rate). Synthetic tests exclude the live audio device and concurrent Worker load.

## On the host

- Verify the plugin URI, 21 ports, profile selection and graph updates. Try an invalid path and recover.
- Save after Ready, restart and compare the sound. Check that failed loads cannot overwrite a working preset.
- Run [DI tests](REAL_DI_VALIDATION.md), verify audio resumes after recording and cancellation, and measure [live performance](PERFORMANCE.md) at supported rates and buffer sizes.
- Test [rollback](INSTALL.md) with a backup and reopen an older preset.

## Package a build

From the source directory, choose an unused output directory. The first command creates the source ZIP and its checksums. The second builds Debian 13 `.deb` packages and the formal full-install archive, gated on a passing formal Debian qualification report (`qualification-deb/report.json` produced from `build-deb-qual` above). Run on each target architecture.

```sh
python3 tools/package.py --output dist/source
bash tools/build-deb.sh --output dist/deb --source \
  --release --qualification-report qualification-deb/report.json
bash tests/verify-deb.sh --deb-dir dist/deb
```

Pass `GO_EXECUTABLE=/path/to/go` if Go 1.27.5+ is not on `PATH` or `/usr/local/go/bin/go`. `tools/build-deb.sh` builds and verifies all artifacts in a temporary staging directory before publishing them to `--output`, so a failed release check leaves no formal artifacts behind.

Update `tools/source-files.txt` when adding or removing files. Source packaging checks versions and local documentation links. Formal Debian release archives require all automated qualification checks to pass and invoke `tools/package.py --verify-deb-release` to validate ELF architecture, allocated ELF section (`SHF_ALLOC`) correspondence, SHA-256 checksums, source digest freshness, file non-overlap, and all repeated timing CSVs; builds without `--release --qualification-report` are labeled `-unqualified.tar.gz` for verification only. Neither command publishes files.

## Publishing a release

Use a GitHub tag ruleset to restrict creation, updates and deletion of `v*` tags to release maintainers. Push a protected tag matching the reviewed release version (for example, `v1.0.0`). Unprotected tags skip the `attest` job.

After all jobs pass, extract the `release-assets` artifact from that run. [Verify the provenance](INSTALL.md) of every release file and run `sha256sum -c *-SHA256SUMS.txt`. Attach the source ZIP, both architectures' `.deb` packages and full-install archives, and the combined checksum file to the release unchanged. If the job was skipped or verification fails, stop publication. The workflow does not publish a GitHub Release.

## Repeat measurements

After the Release build above, use a new output name for each session.

```sh
python3 tools/qualify.py --build build --output qualification-device --repeat 3 --archive
```

This runs CTest, metadata checks, one normal run, three extended runs and the host test. Every run must pass. The private evidence archive `qualification-device.tar.gz` is written even on timing failure. Review paths and system details before sharing. Before/after JSON snapshots include available frequency (kHz) and thermal (millidegrees Celsius) readings. Event CSVs list zero-based missed blocks and FFT boundaries. Summary fault and context-switch counts span a whole condition. The host_rt.stderr file times Worker jobs separately. worker_large.log alternates two pinned positional targets, with the first two requests populating the cache.

Run `python3 tools/generate_examples.py` to verify both examples or add `--output new-examples` to reproduce them in a new directory.

## Studio and Worker checks

CTest runs `go test ./...` from the repository root. The required Linux x86-64 CI job runs `go test -race ./...` separately with Go 1.27.5. Release jobs depend on it. A local qualification does not certify race detection.

Use `--worker-dir DIR` with an existing writable directory to place the large synthetic profiles there. For a quick comparison after qualification, run the following from the source root on Linux with enough free space on both filesystems.

```sh
mkdir -p worker-storage
RESOMATCHA_WORKER_TIMING=1 RESOMATCHA_WORKER_DIR=/dev/shm build/resomatcha-prepared-cache-test
RESOMATCHA_WORKER_TIMING=1 RESOMATCHA_WORKER_DIR="$PWD/worker-storage" build/resomatcha-prepared-cache-test
```

Compare worker_large.log or the output above. Times are in microseconds. digest_read covers read calls during verification. hash includes file setup and SHA-256 excluding those reads. parse includes streamed input, aggregation and diagnostics. ir includes bank and curve preparation. cache covers prepared lookup and copying excluding digest verification. Other overhead is included in the total. Files are freshly written and may reside in the OS cache. Record the filesystem used. Re-run qualification with the current tools before packaging. Every timing CSV, including event logs, must be present and unchanged.
