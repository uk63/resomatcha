# DI recording tests

English · [日本語](REAL_DI_VALIDATION.ja.md)

Record a clean Hi-Z signal at low monitoring volume. Keep gain, sample rate and pickup settings documented. Disable processing and normalization. Avoid clipping. Use mono 48 kHz WAV files and keep a separate take for listening tests.

For Classic, leave at least 0.5 seconds before the first note and 1.2 seconds after the final attack. For Guided, record three seconds per note with 0.5 seconds of lead-in, lowest string first, starting on each open string.

```sh
build/resomatcha capture classic source.wav -o source.gtprofile --instrument guitar-6 --pickup bridge
build/resomatcha capture classic target.wav -o target.gtprofile --instrument guitar-6 --pickup bridge
build/resomatcha ir source.gtprofile target.gtprofile -o converted-ir.wav --algorithm enhanced --rate 48000 --gain-safety reject --max-correction 12
build/resomatcha capture guided -o bass.gtprofile --instrument bass-5-half-down take-{01..45}.wav
```

Repeat with standard and half-step-down six- and seven-string guitars, standard four-string bass and half-step-down five-string bass. Compare repeated captures of each instrument, then assess tone and level on the separate take. Use new filenames to protect saved presets.
