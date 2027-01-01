# 導入と更新

[English](INSTALL.md) · 日本語

必要なパッケージだけを選んで導入できます。`.deb` のインストールだけでは、`resomatcha-studio.service` は自動有効化・自動起動されません。Debian 12 以前、その他の Linux 環境、またはソースからのビルドは[ソースからのビルド](BUILD.ja.md)を参照してください。

| パッケージ | 収録内容 | 必須実行時依存 |
|---|---|---|
| `resomatcha-lv2` | `/usr/lib/lv2/ResoMatcha.lv2/`（`resomatcha.so`、`manifest.ttl`、`plugin.ttl`） | C++ ランタイムと OpenSSL `libcrypto` のみ（Studio、CLI、Go、Python、PiPedal、systemd 不要） |
| `resomatcha-tools` | `/usr/bin/resomatcha`、`/usr/libexec/resomatcha/resomatcha-dsp`、Bash/Zsh/Fish 補完 | C++ ランタイムのみ（LV2、Studio、PiPedal、Python、各シェルパッケージ不要） |
| `resomatcha-studio` | `/usr/bin/resomatcha-studio`、`/usr/lib/systemd/system/resomatcha-studio.service`、`/usr/lib/tmpfiles.d/resomatcha-studio.conf`、`/etc/resomatcha/studio.conf`、専用ユーザー `resomatcha` | 同一バージョンの `resomatcha-tools` と `adduser`（LV2、PiPedal、`sudo`、`alsa-utils`、Python 不要） |
| `resomatcha-pipedal` | `/usr/libexec/resomatcha/resomatcha-audio-ctl`、systemd drop-in（`10-pipedal.conf`）、`tmpfiles.d` 共有領域設定、管理下の `/etc/sudoers.d/resomatcha-studio` | 同一バージョンの `resomatcha-studio`、`sudo`、`alsa-utils`（`.deb` 版・手動導入版の PiPedal で `pipedal_d` と `/var/pipedal/audio_uploads` が存在する環境に対応。LV2・Python 不要） |

## 配布物の検証

アーキテクチャを確認します（`aarch64` は `arm64`、`x86_64` は `amd64`）。配布 `.deb` は Debian 13（Trixie）および相当の Raspberry Pi OS 13 を対象としています。

```sh
arch=$(dpkg --print-architecture)
echo "Architecture: $arch"
```

導入前に GitHub CLI で配布元とタグを検証し、`resomatcha-v1.0.0-SHA256SUMS.txt` で SHA-256 を照合します。検証に失敗したら中止してください。

**フルインストール用アーカイブの検証:**

```sh
repo=uk63/resomatcha
arch=$(dpkg --print-architecture)
gh attestation verify "resomatcha-v1.0.0-debian13-${arch}.tar.gz" --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/validation.yml" --source-ref refs/tags/v1.0.0
sha256sum --ignore-missing -c resomatcha-v1.0.0-SHA256SUMS.txt
```

**個別 `.deb` のみダウンロードした場合の検証**（例: `resomatcha-lv2`）:

```sh
repo=uk63/resomatcha
arch=$(dpkg --print-architecture)
deb="resomatcha-lv2_1.0.0-1_${arch}.deb"
gh attestation verify "$deb" --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/validation.yml" --source-ref refs/tags/v1.0.0
grep -F "  ${deb}" resomatcha-v1.0.0-SHA256SUMS.txt | sha256sum -c -
```

ロールバック用に前バージョンの `.deb` を保管しておいてください。

## Debian パッケージの導入

### LV2 単体

導入・更新前に LV2 ホストを停止してください。PiPedal 環境では事前に `pipedald` を停止し、導入後に起動・稼働確認を行います（PiPedal を使用しない場合は `pipedald` の行は不要です）。

```sh
arch=$(dpkg --print-architecture)
# PiPedal 環境のみ: sudo systemctl stop pipedald
sudo apt install "./resomatcha-lv2_1.0.0-1_${arch}.deb"
# PiPedal 環境のみ: sudo systemctl start pipedald && systemctl is-active pipedald
```

`lilv-utils` がある環境では次で検出を確認できます。

```sh
lv2ls | grep -x 'urn:resomatcha:lv2'
lv2info urn:resomatcha:lv2
```

### CLI 単体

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

Bash（`/usr/share/bash-completion/completions/resomatcha`）、Zsh（`/usr/share/zsh/vendor-completions/_resomatcha`）、Fish（`/usr/share/fish/vendor_completions.d/resomatcha.fish`）向けの静的補完ファイルが自動配置されます（各シェル本体の必須依存はありません）。手動出力には `resomatcha completion bash` / `zsh` / `fish` を使用できます。

### Studio 単体（PiPedal なし）

LV2・PiPedal・`sudo`・`alsa-utils` なしで、プロファイル管理・WAV 取り込み・Inspect・IR 出力を利用できます。

```sh
arch=$(dpkg --print-architecture)
sudo apt install "./resomatcha-tools_1.0.0-1_${arch}.deb" "./resomatcha-studio_1.0.0-1_${arch}.deb"
```

導入時に Debian 標準の `adduser --system` によりロック済みのログイン不可システムユーザー `resomatcha`（主グループ `resomatcha`、ホーム `/nonexistent`、`sudo` 非所属）が作成されます。無関係な既存アカウントがある場合は変更せず中止します。サービスは既定で無効のまま配置されます。

```sh
sudo systemctl enable --now resomatcha-studio
systemctl status resomatcha-studio
journalctl -u resomatcha-studio -n 30 --no-pager
curl -fsS http://127.0.0.1:8085/api/health
```

サービスを使わずに一般ユーザーで手動起動する場合は、次を実行して http://127.0.0.1:8085/ を開きます。

```sh
mkdir -p "$HOME/ResoMatcha"
resomatcha-studio --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

### PiPedal 連携を含むフル構成（LV2 + CLI + Studio + PiPedal）

フルインストール用アーカイブには 4 パッケージ（`resomatcha-lv2`、`resomatcha-tools`、`resomatcha-studio`、`resomatcha-pipedal`）が収録されています。

> **直接録音権限に関する注意**: `resomatcha-pipedal` の導入には既存の PiPedal 環境（`pipedal_d` グループおよび `/var/pipedal/audio_uploads`）が必要で、`sudo`・`alsa-utils`・systemd の `SupplementaryGroups=pipedal_d audio`・制限された `/etc/sudoers.d/resomatcha-studio` により直接録音権限が付与されます。`.deb` 版および手動導入版の PiPedal のどちらにも対応します。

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

`resomatcha-lv2` を省いて `resomatcha-tools`・`resomatcha-studio`・`resomatcha-pipedal` のみを導入したり、後から `resomatcha-pipedal` だけを単独で追加・削除することもできます。

## サービス管理と設定

Studio には **認証がありません**。TCP `8085` へのアクセスは信頼できる LAN に限定し、インターネットへ直接公開しないでください。

```sh
sudo systemctl enable --now resomatcha-studio
sudo systemctl disable --now resomatcha-studio
sudo systemctl restart resomatcha-studio
systemctl status resomatcha-studio
journalctl -u resomatcha-studio
curl -fsS http://127.0.0.1:8085/api/health
```

待受アドレス（ローカル専用は `RESOMATCHA_STUDIO_HOST=127.0.0.1`）、ポート、ライブラリ先、State ファイル、ALSA 既定値（`RESOMATCHA_ALSA_*`）は `/etc/resomatcha/studio.conf` を編集します（systemd の `EnvironmentFile` として `KEY=VALUE` で読み込まれ、シェルコードとして実行されません）。編集後は録音中でないことを確認し、`sudo systemctl restart resomatcha-studio` を実行します。

`resomatcha-pipedal` 導入時は以下が追加されます。
- `/usr/lib/systemd/system/resomatcha-studio.service.d/10-pipedal.conf`: `After=pipedald.service`、サービスプロセス限定の `SupplementaryGroups=pipedal_d audio`（`resomatcha` アカウント自体へ恒久的なグループ追加は行いません）、`UMask=0002`、`RESOMATCHA_PIPEDAL_INTEGRATION=1`、既定 `RESOMATCHA_LIBRARY_DIR=/var/pipedal/audio_uploads/ResoMatcha`（直後に `/etc/resomatcha/studio.conf` を再読込するため管理者の明示指定が常に優先）
- `/usr/lib/tmpfiles.d/resomatcha-pipedal.conf`: `/var/pipedal/audio_uploads/ResoMatcha`・`Source`・`Target` のみを非再帰で `2775` / グループ `pipedal_d` に整備
- `/usr/libexec/resomatcha/resomatcha-audio-ctl` および `/etc/sudoers.d/resomatcha-studio`（`root:root`、`0440`、`visudo` 検証済、`NOSETENV`、`pipedald` の `stop`/`start` 限定）

`sudo apt remove resomatcha-pipedal` で連携を解除すると、未改変のパッケージ由来 `/etc/sudoers.d/resomatcha-studio`・drop-in・ヘルパーが即座に撤去され、稼働中の Studio は自動的に `pipedal_d`/`audio` 権限なしの単体モードへ再起動されます。管理者が `/etc/sudoers.d/resomatcha-studio` を編集した場合（SHA-256 で検知）は更新時に変更が保持され、削除時も無断削除されません。

## ライブラリの共有と切り替え

- **単体利用の既定**: `/var/lib/resomatcha-studio/profiles`（`resomatcha:resomatcha` 専用、`UMask=0027`）
- **PiPedal 連携の既定**: `/var/pipedal/audio_uploads/ResoMatcha`（グループ `pipedal_d`、ディレクトリ `2775` setgid、共有プロファイル `0660`、共有ロック `0640`）
- **個人用 CLI 出力**: 共有先以外では既定 `0600`。別の共有先を使う場合は、準備済みの setgid ディレクトリの絶対パスを `RESOMATCHA_SHARED_LIBRARY_DIR` に指定してください。

`resomatcha-pipedal` の追加・削除時に既存プロファイルが自動移動・上書き・削除されることはありません。明示的に移行または固定する場合は、`/etc/resomatcha/studio.conf` に `RESOMATCHA_LIBRARY_DIR=...` を設定して再起動するか、`resomatcha library pack` / `unpack` を使用してください。

PiPedal 共有ライブラリを CLI から操作する場合は `pipedal_d` グループを指定します。

```sh
lib=/var/pipedal/audio_uploads/ResoMatcha
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library add /tmp/input.gtprofile "$lib" --role Source --name Guitar
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library pack "$lib" "$lib/backup.zip"
sudo -u resomatcha -g pipedal_d -- /usr/bin/resomatcha library unpack "$lib/backup.zip" "$lib/Restored"
```

バックアップは共有先の外にも保管し、同時書き込みを避けてください。

## 更新・復旧・ロールバック・削除

更新、ダウングレード、削除の前に録音を終了してください。PiPedal 環境では `pipedald` が稼働中であること（`systemctl is-active pipedald`）も確認します。未復旧の `paused.json` が残っている間は、`resomatcha-tools`、`resomatcha-studio`、`resomatcha-pipedal` の交換・削除がメンテナスクリプトで拒否され、音声復旧権限が失われません。

```sh
# 新しいアーカイブから更新・再導入（/etc/resomatcha/studio.conf とサービス状態を保持）
# PiPedal 環境で resomatcha-lv2 を更新する場合は事前に pipedald を停止し、導入後に起動してください
sudo apt install ./resomatcha-*.deb
```

更新が途中で中断した場合は原因を取り除いたうえで `sudo dpkg --configure -a` を実行してください。自動ロールバックに依存せず、旧版へ戻す場合は保管しておいた旧版 `.deb` を導入します。

```sh
sudo apt install --allow-downgrades ./previous/resomatcha-*.deb
```

録音中に `/var/lib/resomatcha-studio/paused.json` を削除しないでください。異常終了後に PiPedal が停止したままの場合は `/var/lib/resomatcha-studio/paused.json` を残したまま `systemctl status pipedald`、`journalctl -u pipedald -n 50 --no-pager`、`journalctl -u resomatcha-studio -n 50 --no-pager` を確認し、`sudo systemctl restart resomatcha-studio`（必要に応じて `sudo systemctl start pipedald && systemctl is-active pipedald` 後に Studio を再起動）で復帰を確認してください。`pipedald.service` が `failed` 状態のとき、Studio は `PiPedal: Unknown` として直接 ALSA 録音を拒否し、`systemctl reset-failed` を自動実行しません。原因を診断・解消したうえで必要に応じて手動でリセット・起動してください。マーカーの破損や読取不能で `PiPedal: Recovery Error` が表示された場合のみ、録音中でないことと `pipedald` の状態を確認したうえで破損ファイルを取り除き、Studio を再起動してください。

サービスの無効化とパッケージの削除:

```sh
# サービスを停止・無効化（studio.conf とプロファイルは保持）
sudo systemctl disable --now resomatcha-studio

# PiPedal 連携のみ解除（未改変のパッケージ由来 sudoers と補助グループ設定を即時撤去）
sudo apt remove resomatcha-pipedal

# 全パッケージの削除（/etc/resomatcha/studio.conf、アカウント、State、プロファイルは保持）
sudo apt remove resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2

# 設定を含めた削除（/etc/resomatcha/studio.conf を削除。
# プロファイル、録音データ、バックアップ、State、アカウントは保持）
sudo apt purge resomatcha-pipedal resomatcha-studio resomatcha-tools resomatcha-lv2
```
