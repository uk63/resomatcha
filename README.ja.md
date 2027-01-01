# ResoMatcha（レゾマッチャ）

*Tone Matching for Guitar & Bass*

1.0.0 · [English](README.md) · 日本語

ResoMatcha はギターとベース用のモノラル LV2 プラグインです。2つの楽器プロファイルを使い、入力した原音の音色を目標の音色に近づけます。Studio でプロファイルの録音と管理ができます。

[`.deb` 導入と更新](docs/INSTALL.ja.md) · [ソースからのビルド](docs/BUILD.ja.md) · [Studio](studio/README.ja.md) · [実機検証](docs/QUALIFICATION.ja.md) · [変更履歴](CHANGELOG.ja.md)

## クイックスタート

必要な構成だけを選んで導入できます（LV2 プラグイン `resomatcha-lv2`、CLI `resomatcha-tools`、Studio Web UI `resomatcha-studio`、任意の PiPedal 直接録音連携 `resomatcha-pipedal`）。Debian 13 および Raspberry Pi OS 13 では `apt` による `.deb` 導入を推奨します（Python・Go・CMake 不要）。Debian 12 やその他の Linux 環境では[ソースからのビルド](docs/BUILD.ja.md)を参照してください。

`arch=$(dpkg --print-architecture)` でアーキテクチャ（`aarch64` は `arm64`、`x86_64` は `amd64`）を確認し、事前にダウンロードを検証してください（[配布物の検証](docs/INSTALL.ja.md#配布物の検証)）。

### LV2 のみ

`/usr/lib/lv2/ResoMatcha.lv2/` のみを配置します。Studio、CLI、PiPedal、Go、Python、systemd への必須依存はありません。事前に LV2 ホストを停止してください（PiPedal 環境では `pipedald` を停止し、導入後に起動・稼働確認を行います）。

```sh
arch=$(dpkg --print-architecture)
sudo apt install "./resomatcha-lv2_1.0.0-1_${arch}.deb"
```

### PiPedal 連携を含むフル構成

4 パッケージ（`resomatcha-lv2`、`resomatcha-tools`、`resomatcha-studio`、任意の `resomatcha-pipedal`）を収録します。`resomatcha-pipedal` の導入には既存の PiPedal 環境（`pipedal_d`・`/var/pipedal/audio_uploads`）が必要で、制限された直接録音権限（`sudo`、`alsa-utils`、`SupplementaryGroups=pipedal_d audio`、`/etc/sudoers.d/resomatcha-studio`）が付与されます。PiPedal 連携が不要な場合は `./resomatcha-*.deb` ではなく必要なパッケージのみを導入してください。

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

Studio には **認証がない** ため信頼できる LAN 内で使用し、待受先・ポート・ライブラリ先・ALSA 設定は `/etc/resomatcha/studio.conf` で調整してください。

### 目的別ドキュメント

- **CLI 単体・Studio 単体・検証・更新・削除**: [導入と更新](docs/INSTALL.ja.md)
- **ソースからのビルド（Go 不要の LV2・CLI・Studio 手動起動・ローカル `.deb` 生成・上級者向け `/usr/local` サービス）**: [ソースからのビルド](docs/BUILD.ja.md)
- **Studio の操作・録音・取り込み・Export IR**: [Studio ガイド](studio/README.ja.md)
- **正式リリース検証・リアルタイム測定**: [実機検証](docs/QUALIFICATION.ja.md)

## 初めて使うとき

1. アンプとキャビネットの前に ResoMatcha を配置します。44.1 または 48 kHz のモノラル DI を使い、音量を下げて始めます。
2. Source に入力楽器、Target に目標の音色を選びます。`.gtprofile` ファイル、または対応するプレーンテキスト形式の XT ファイルを利用できます。片方だけの場合、フィルターは原音を通します。
3. まず Enhanced、最大補正 12 dB、Gain Safety は Reject に設定します。Profile Gain、Regularized、Confidence Matching はオフにします。
4. **Ready** を確認してから保存します。エラー時は直前の有効なフィルターが動作します。プリセットはファイルのパスと内容に依存するため、元のファイルを残してください。

## Studio

信頼できる LAN から http://pipedal.local:8085/ を開きます。詳しくは [Studio ガイド](studio/README.ja.md) を参照してください。

ResoMatcha プロファイル、対応する平文 XT プロファイル、およびそれらを含む ZIP アーカイブをインポートできます。**Library → Import Profiles → Preview** で保存先を確認し、必要な項目を選んで **Import selected** を押します。[対応形式と制限](studio/README.ja.md#プロファイルの取り込み)。

## 楽器プリセット

Classic は最大36音です。42・45ポジションには Guided を使います。試験的な Reference 録音には Classic、6弦標準、48 kHz、ノイズ処理オフが必要です。ベースの録音には Enhanced を使います。

| ID | プリセット | CLI 名 | 開放弦 | Guided 音数 | 開始周波数 |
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

Drop C# は Drop D から全弦を半音下げた設定です。最低音は6弦ギターで C#2（約 69.30 Hz）、4弦ベースで C#1（約 34.65 Hz）です。

## コマンドライン

`resomatcha-tools` を導入すると `resomatcha` が `/usr/bin` に、Bash / Zsh / Fish の Tab 補完が標準ディレクトリに配置されます（ソースビルド時は `build/resomatcha` を実行します）。Guided は Bash で実行し、最低音弦から各弦の開放、フレット順に1音ずつ2〜3秒の WAV を渡します。出力先は毎回新しくします。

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

### ライブラリと品質確認

```sh
resomatcha library add source.gtprofile ./library --role Source --name "My guitar"
resomatcha library pack ./library ./backup.zip
resomatcha library unpack ./backup.zip ./restored-library
resomatcha library inspect example.gtprofile
resomatcha quality source-guided.gtprofile > quality.csv
```

### IR の出力

Studio の Inspect でインパルス応答を生成し、**Export IR** からモノラル 32-bit Float WAV としてダウンロードできます。

コマンドラインでは `--algorithm`、`--rate`、`--weight`（Spectral Morph の割合 `0..100`%。線形 Blend とは異なります）、`--regularization-floor`（`-60..-20` dB）、`--gain-safety`、`--max-correction`（`3..24` dB）などの名前付きオプションを指定します。`--gain-safety raw` はオフライン検証専用です。

```sh
resomatcha ir source.gtprofile target.gtprofile -o out.wav
resomatcha ir source.gtprofile target.gtprofile \
  --output out.wav \
  --algorithm regularized \
  --rate 48000 \
  --weight 75 \
  --gain-safety trim
```

### シェル補完

Debian パッケージでは Bash・Zsh・Fish の補完ファイルが自動配置されます。手動で出力する場合は次を実行します。

```sh
resomatcha completion bash
resomatcha completion zsh
resomatcha completion fish
```

## 関連資料

- [PiPedal グラフ更新の修正（任意）](optional/pipedal-plot-fix/README.ja.md)
- [性能測定](docs/PERFORMANCE.ja.md) · [検証と復元](docs/QUALIFICATION.ja.md) · [DI 録音テスト](docs/REAL_DI_VALIDATION.ja.md)

ResoMatcha は独立したプロジェクトです。他社製品への言及は互換性の説明に限ります。他社のファームウェア、純正プロファイル、IR は配布していません。利用権のあるプロファイルだけを取り込んでください。

[MIT ライセンス](LICENSE) · [第三者ライセンス](THIRD_PARTY_NOTICES)
