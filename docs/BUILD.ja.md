# ソースからのビルド

[English](BUILD.md) · 日本語

Debian 13 および Raspberry Pi OS 13 では、更新と削除を `apt` / `dpkg` で一元管理できる配布 `.deb` パッケージ（[導入と更新](INSTALL.ja.md)）または[ローカルでの Debian パッケージ生成](#ローカルでの-debian-パッケージ生成)を推奨します。Debian 12 以前、その他の Linux 環境、またはカスタム prefix への導入では以下の CMake 手順を使用してください。

`cmake --install` 単体では、システムアカウント作成、`/etc/sudoers.d` の変更、systemd サービス起動、PiPedal 設定変更を一切行いません。既定（`RESOMATCHA_INSTALL_PIPEDAL_HELPER=OFF`）では、`--component PiPedal` を明示しない限り特権ヘルパーは配置されません。

## ソースの取得と展開

ソースアーカイブのチェックサムを検証してから展開し、展開先ディレクトリへ移動します。以降のコマンドは特記のない限り `resomatcha` ディレクトリをカレントとして実行します。

```sh
sha256sum --ignore-missing -c resomatcha-v1.0.0-SHA256SUMS.txt && \
unzip resomatcha-v1.0.0-source.zip && \
cd resomatcha
```

## 前提パッケージ

### 通常ビルドと通常開発試験（Python 不要）

- **全ビルド（LV2 プラグインおよび内部 C++ DSP）**: C++20 コンパイラ、CMake 3.21 以上、OpenSSL（`libssl-dev`）、LV2 SDK（`lv2-dev`）、`pkgconf`
- **公開 CLI（`resomatcha`）および Studio（`resomatcha-studio`）**: Go 1.27.5 以上
- ビルド、インストール、通常実行、通常開発試験のいずれにも **Python は不要** です。

```sh
sudo apt install build-essential cmake libssl-dev lv2-dev pkgconf
```

Debian 13 の `apt` が提供する `golang-go` は Go 1.24 であり、必須要件の Go 1.27.5 以上より古いため、[公式の Go 1.27.5 以上](https://go.dev/dl/)をオフラインで配置（例: `/usr/local/go` へ展開し `/usr/local/go/bin` を `PATH` へ追加）するか、`-DGO_EXECUTABLE=/path/to/go`（`.deb` ビルド時は `GO_EXECUTABLE=/path/to/go`）を指定してください。オフラインビルド時は `GOTOOLCHAIN=local` を使用します。

### ローカルでの Debian パッケージ生成に必要なパッケージ

```sh
sudo apt install build-essential cmake debhelper dpkg-dev lintian libssl-dev lv2-dev pkgconf
```

### 完全検証に必要なパッケージ（任意・正式検証専用）

正式検証の手順は[実機検証](QUALIFICATION.ja.md)を参照してください。

```sh
sudo apt install python3 python3-rdflib python3-scipy binutils lilv-utils
```

## 配置先の役割

| 配置先 | 所有者 | 主な用途 |
|---|---|---|
| `$HOME/.local` および `$HOME/.lv2` | 現在のユーザー（`sudo` 不要） | 個人 DAW、個人 CLI、systemd なしの Studio 手動起動 |
| `/usr/local` | `root`（`sudo` 必要） | システム全体への LV2/CLI（PiPedal 参照可）および手動 `/usr/local` サービス運用 |
| `/usr` | `dpkg` / `apt` | Debian パッケージ（[導入と更新](INSTALL.ja.md)） |

CMake キャッシュによる設定混在を防ぐため、用途ごとに独立したビルドディレクトリ（`build-lv2`、`build-lv2-sys`、`build-cli`、`build-studio`、`build-service`、`build`）を使用してください。

## LV2 プラグインのみ

Go、Python、Studio、PiPedal、systemd は不要です。`~/.lv2`、`/usr/local/lib/lv2`、`/usr/lib/lv2` へ同一 URI（`urn:resomatcha:lv2`）を重複配置しないでください。

### 個人 DAW 向け（`$HOME/.lv2`）

```sh
cmake -S . -B build-lv2 -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=OFF \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_LV2_DIR="$HOME/.lv2" && \
cmake --build build-lv2 --target resomatcha -j2 && \
cmake --install build-lv2 --component LV2
```

### システム全体／別ユーザーホスト向け（`/usr/local/lib/lv2`、PiPedal を含む）

先に設定とビルドを完了します:

```sh
cmake -S . -B build-lv2-sys -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DCMAKE_INSTALL_PREFIX=/usr/local -DRESOMATCHA_LV2_DIR=lib/lv2 \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=OFF \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON && \
cmake --build build-lv2-sys --target resomatcha -j2
```

PiPedal 以外の環境への導入（事前に LV2 ホストを終了）:

```sh
sudo cmake --install build-lv2-sys --component LV2
```

PiPedal 環境への導入（ビルド成功後にのみ `pipedald` を停止します。停止後に導入が失敗した場合は原因を解消し `sudo systemctl start pipedald && systemctl is-active pipedald` で復帰してください）:

```sh
sudo systemctl stop pipedald && \
sudo cmake --install build-lv2-sys --component LV2 && \
sudo systemctl start pipedald && systemctl is-active pipedald
```

LV2 の認識確認（`lv2info` がない場合は `lilv-utils` を導入）:

```sh
lv2ls | grep -x 'urn:resomatcha:lv2'
lv2info urn:resomatcha:lv2
```

## CLI のみ

`resomatcha`、内部 `resomatcha-dsp`（`libexec/resomatcha` 配下）、および Bash / Zsh / Fish 静的補完をビルドします。

```sh
cmake -S . -B build-cli -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=OFF -DRESOMATCHA_BUILD_CLI=ON && \
cmake --build build-cli -j2
```

### 個人向け導入（`$HOME/.local`）

```sh
cmake --install build-cli --component CLI --prefix "$HOME/.local"
```

個人向け CLI の動作確認:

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

### システム全体への導入（`/usr/local`）

```sh
sudo cmake --install build-cli --component CLI --prefix /usr/local
```

システム全体 CLI の動作確認:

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

### シェル補完の有効化（任意）

Bash（`~/.bashrc`）:

```sh
source <(resomatcha completion bash)
```

Zsh（`~/.zshrc`）:

```sh
source <(resomatcha completion zsh)
```

Fish（`~/.config/fish/completions/resomatcha.fish`）:

```sh
resomatcha completion fish > ~/.config/fish/completions/resomatcha.fish
```

## Studio 手動起動

Studio は同じ prefix 配下の `CLI` コンポーネント（`resomatcha-dsp`）を利用します（両コンポーネント間のファイル重複はありません）。systemd、sudoers、PiPedal は不要です。

```sh
cmake -S . -B build-studio -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF \
  -DRESOMATCHA_BUILD_STUDIO=ON -DRESOMATCHA_BUILD_CLI=ON && \
cmake --build build-studio -j2 && \
cmake --install build-studio --component CLI --prefix "$HOME/.local" && \
cmake --install build-studio --component Studio --prefix "$HOME/.local" && \
mkdir -p "$HOME/ResoMatcha" && \
"$HOME/.local/bin/resomatcha-studio" --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

http://127.0.0.1:8085/ を開きます（`curl -fsS http://127.0.0.1:8085/api/health` でも確認可能）。`--host` 省略時は `0.0.0.0:8085` で待ち受けます（認証なしのため信頼できる LAN 限定）。`--build-dir` 未指定時は `--repo-dir` を基準に `build/resomatcha-dsp` を探します。`RESOMATCHA_PIPEDAL_INTEGRATION=0` は `RESOMATCHA_AUDIO_CTL` の明示にかかわらず連携を無効にします。それ以外では明示したパスを直接使用します。パス未指定で連携が `1` の場合は `--repo-dir` 配下の `tools/resomatcha-audio-ctl` も探索対象です。両方とも未指定なら導入先の `../libexec/resomatcha/resomatcha-audio-ctl` のみを確認し、存在しなければ単体モードになります。操作方法は[Studio ガイド](../studio/README.ja.md)を参照してください。

## Studio の systemd サービス化と任意の PiPedal 連携

`.deb` パッケージを使用しない環境向けの `/usr/local` 構成です。ソースツリー専用の補助スクリプト `deploy/studio-service.sh` はリポジトリ内の systemd・tmpfiles・`studio.conf`・sudoers テンプレートを再利用し、`.deb` との混在や録音中・復旧未完了（`paused.json`）時の変更を拒否し、既存の `/etc/resomatcha/studio.conf` と管理者編集済み sudoers を保全したうえで `visudo` 検証と失敗時ロールバックを行います。`/usr/local/bin` へはインストールされません。

### Studio 単体サービス（`/usr/local`）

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

動作確認は `curl -fsS http://127.0.0.1:8085/api/health`、`systemctl status resomatcha-studio`、`journalctl -u resomatcha-studio -n 30 --no-pager` で行います。待受アドレスや ALSA 設定を変更する場合は `/etc/resomatcha/studio.conf` を編集し、録音中でないときに `sudo systemctl restart resomatcha-studio` を実行してください。

### 任意の PiPedal 連携

既存の PiPedal 環境（`pipedal_d` グループ、`/var/pipedal/audio_uploads`、`sudo`、`arecord`、`visudo`）が必要です。`--component PiPedal` の導入時に `--prefix` を上書きしないでください。

```sh
sudo cmake --install build-service --component PiPedal && \
sudo bash deploy/studio-service.sh enable-pipedal && \
sudo systemctl restart resomatcha-studio
```

### PiPedal 連携の解除と手動サービスの解除

Studio 単体サービスへ戻す（未改変の手動 sudoers・drop-in・tmpfiles を解除し、管理者編集済み設定とプロファイルは保持）:

```sh
sudo bash deploy/studio-service.sh disable-pipedal
```

手動サービス設定と未改変の sudoers を解除（`studio.conf`、管理者編集済み設定、プロファイル、アカウント、バイナリは保持）:

```sh
sudo bash deploy/studio-service.sh uninstall
```

## ローカルでの Debian パッケージ生成

Debian 13 および Raspberry Pi OS 13 では、ローカルで `.deb` を生成し `apt` で導入する方法を推奨します。Python は不要で、Go はオフライン（`GOTOOLCHAIN=local`、`GOPROXY=off`）で動作します。

```sh
bash tools/build-deb.sh --output dist/deb --source && \
bash tests/verify-deb.sh --deb-dir dist/deb
```

必要なパッケージを `dist/deb` から直接導入します（正式検証済みパッケージの生成は[実機検証](QUALIFICATION.ja.md)を参照）。

Studio 単体（LV2・PiPedal なし）:

```sh
arch=$(dpkg --print-architecture) && \
sudo apt install "./dist/deb/resomatcha-tools_1.0.0-1_${arch}.deb" \
                 "./dist/deb/resomatcha-studio_1.0.0-1_${arch}.deb"
```

PiPedal 連携を含むフル 4 パッケージ構成（事前に `pipedald` を停止し、導入後に起動・確認します。停止後に `apt install` が失敗した場合は原因を解消し `sudo systemctl start pipedald && systemctl is-active pipedald` で復帰してください）:

```sh
sudo systemctl stop pipedald && \
sudo apt install ./dist/deb/resomatcha-*.deb && \
sudo systemctl start pipedald && systemctl is-active pipedald
```

`.deb` 版のサービス管理・更新・削除は[導入と更新](INSTALL.ja.md)を参照してください。

## ソース導入の更新と削除

### Studio 単体サービス（`/usr/local`）の更新

ビルド失敗で稼働中のサービスを止めないよう先にビルドを完了してから、事前チェック（録音中・未復旧状態の検出）・停止・再導入・設定同期・起動を `&&` で連結して実行します:

```sh
cmake --build build-service -j2 && \
sudo bash deploy/studio-service.sh check && \
sudo systemctl stop resomatcha-studio && \
sudo cmake --install build-service --component CLI && \
sudo cmake --install build-service --component Studio && \
sudo bash deploy/studio-service.sh install && \
sudo systemctl start resomatcha-studio
```

### PiPedal 連携済み Studio サービス（`/usr/local`）の更新

`check --pipedal` を実行し、`--component PiPedal` の再導入と `enable-pipedal` の再適用も合わせて実施します:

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

サービス停止後に更新が失敗した場合は、`journalctl -u resomatcha-studio -n 50 --no-pager` および `sudo visudo -c` でエラー内容を確認して設定や権限の問題を解消し、`sudo bash deploy/studio-service.sh check`（PiPedal 連携時は `check --pipedal`）が通ることを確認してから `resomatcha-studio` を再起動してください。

### ソース導入バイナリの削除

ソースツリー専用の補助スクリプト `deploy/uninstall.sh` は、指定した prefix とコンポーネントに属する CMake 配置済みの既知ファイルのみを削除し、`ResoMatcha.lv2` 内の未知ファイルや `dpkg` 管理下ファイルを保護します。また、同一 prefix に `Studio` が残った状態での `CLI` 単独削除や、`/usr/local` のサービス稼働中・録音復旧待ち（`paused.json`）状態での削除を拒否します。

削除対象と阻害要因を非破壊で確認（`--dry-run`）:

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --lv2-dir "$HOME/.lv2" --dry-run
```

個人向け導入（`$HOME/.local` と `$HOME/.lv2`）の削除:

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --lv2-dir "$HOME/.lv2"
```

システム全体 `/usr/local` の削除対象を事前に確認（`--dry-run`）:

```sh
sudo bash deploy/uninstall.sh --prefix /usr/local --dry-run
```

システム全体 `/usr/local` のバイナリ削除（手動サービス設定済みなら先に `sudo bash deploy/studio-service.sh uninstall` を実行）:

```sh
sudo bash deploy/uninstall.sh --prefix /usr/local
```

個別コンポーネントの削除（`LV2`、`Studio`、`PiPedal`、または `CLI,Studio` 同時指定）:

```sh
bash deploy/uninstall.sh --prefix "$HOME/.local" --component Studio
```

手動 `/usr/local` から `.deb` へ切り替える場合は、録音を終了してから `sudo bash deploy/studio-service.sh uninstall` と `sudo bash deploy/uninstall.sh --prefix /usr/local` を実行し、`apt` で `.deb` パッケージを導入してください（`/etc/resomatcha/studio.conf`、プロファイル、互換性のある `resomatcha` アカウントは保持されます）。

## 通常開発試験（Python 不要）

C++、Go 単体・互換、CLI、Studio API、直接録音 API、音声制御ヘルパー、CMake インストール検証をすべて Python なしで実行します。

```sh
umask 022 && \
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DRESOMATCHA_REQUIRE_LV2_SDK=ON && \
cmake --build build -j2 && \
ctest --test-dir build --output-on-failure
```

任意の Studio UI テスト（Node.js）:

```sh
cmake -S . -B build-ui -DCMAKE_BUILD_TYPE=Release -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_UI_TESTS=ON && \
ctest --test-dir build-ui -L UI --output-on-failure
```

Python・RDFLib・SciPy による完全検証およびリアルタイム qualification は[実機検証](QUALIFICATION.ja.md)を参照してください。
