# ResoMatcha Studio

[English](README.md) · 日本語

Studio は任意です。Debian `.deb` 版の導入とサービス設定は[導入と更新](../docs/INSTALL.ja.md)、ソースからの手動起動や `/usr/local` サービス化は[ソースからのビルド](../docs/BUILD.ja.md)を参照してください。systemd・sudoers・PiPedal を使わずに手動起動する場合は次を実行します。

```sh
mkdir -p "$HOME/ResoMatcha"
resomatcha-studio --host 127.0.0.1 --library-dir "$HOME/ResoMatcha"
```

PiPedal 非連携の単体モードでも、**Library**、**Import Profiles**、**WAV Capture**、**Inspect**、**Export IR**、およびプロファイル管理（リネーム・移動・削除・結合・バックアップ／復元）はすべて利用でき、ヘッダーの PiPedal 状態バッジは非表示になります。PiPedal 連携の有無と ALSA 録音機能は独立しており、`arecord`（必要に応じて `aplay`）と録音権限のある ALSA デバイスが利用可能であれば、PiPedal なしでも単独で ALSA 直接録音を行えます。利用可能な ALSA デバイスや `arecord` がない場合は `No ALSA capture devices detected.` と表示され、WAV Capture は引き続き利用できます。

PiPedal 連携が有効な環境（`resomatcha-pipedal` や `deploy/studio-service.sh enable-pipedal` 等）では、ヘッダーに `PiPedal: Active`、`PiPedal: Stopped`、`PiPedal: Paused`、`PiPedal: Unknown`、`PiPedal: Resume Failed`、`PiPedal: Recovery Error` が表示されます。PiPedal の状態確認に失敗した場合や、破損・未解決の復旧マーカーを検出した場合は、問題が解消されるまで新規の直接 ALSA 録音とレベル確認を拒否し、Library・Import・Inspect・Export IR・WAV Capture の利用を維持します。

右上のアイコンは現在の表示を示します。ライトは太陽、ダークは月です。既定では端末設定に追従し、押すと反対の明るさに固定されます。もう一度押すと自動に戻ります。

## 接続と設定

PiPedal と同じネットワークから、端末名または IPv4 アドレスにポート `8085` を付けて開きます。例として http://pipedal.local:8085/ を使います。

**認証はありません。** 信頼できる LAN 内で使用し、インターネットに直接公開しないでください。既定ではすべての IPv4 インターフェース（`0.0.0.0`）で待ち受けます。録音やファイル操作ができるため、TCP 8085 への接続は信頼できる端末に限定してください。

待受アドレス、ポート、ライブラリ先、State ファイル、ALSA 設定は `/etc/resomatcha/studio.conf` で変更できます（systemd の `EnvironmentFile` として読み込まれ、シェルコードとして実行されません）。ローカル専用にするには `RESOMATCHA_STUDIO_HOST=127.0.0.1` を設定します。管理者による変更はパッケージ更新後も保持されます。

録音中でないことを確認し、編集後にサービスを再起動します。

```sh
sudo systemctl restart resomatcha-studio.service
```

## プロファイルの取り込み

利用権のあるプロファイルだけを取り込んでください。

1. **Library → Import Profiles** で、1件以上の `.gtprofile`（GTP1〜4、任意の GTM1 ヘッダーに対応）または平文 XT Guitar／Bass（`.txt`）を選びます。直接選択は最大256件です。大量の場合は、対応する平文プロファイルを含む非暗号化 ZIP を1件選びます。
2. フォルダによる分類がないファイルの役割を選び、**Preview** を押します。ZIP 内の `Source/` と `Target/`（`Backup/Source/`、`Backup/Target/` を含む）を認識します。指定の階層や管理ファイルは不要です。
3. 件数と保存先を確認し、必要な項目だけにチェックを入れて **Import selected** を押します。同じ保存先の重複や既存ファイルは上書きしません。別の名前で取り込むには、元ファイルを改名して再度選びます。

ファイルの内容を検証し、CAB、設定ファイル、実行ファイル、不正なプロファイルを除外します。圧縮方式は無圧縮または Deflate に対応します。暗号化された `.zip`、分割 ZIP、ZIP64、ZIP 以外のアーカイブ、入れ子のアーカイブの展開には対応しません。上限はアップロードと展開後がそれぞれ128 MiB、1ファイル64 MiB、ZIP 内4,096項目です。危険なパス、リンク、同一パスの重複、破損、過大な圧縮率を検出すると中止します。Studio のバックアップ全体を別フォルダへ戻す場合は **Restore ZIP** を使います。

一覧にはシンボリックリンクを表示しません。バックアップ時は、リンクによる取りこぼしを防ぐため、リンク切れも含めて 1 件でも検出すると処理を中止します。

## コマンドラインでの管理

`resomatcha library inspect example.gtprofile` でプロファイルの概要を JSON で表示します。CLI は Studio を起動せずに指定したパスを扱えます。Studio の操作範囲は設定したライブラリ内に限られます。

`pack` はプロファイルの階層と元の内容を保持します。Studio の **Restore ZIP** と CLI の `unpack` はどちらも同じバックアップを新規ディレクトリに復元できます。一般の ZIP には **Import Profiles** を使ってください。

## プロファイルの録音

1. Capture で ALSA Direct と Guided または Classic を選び、デバイス、レート、形式、DI チャンネルを確認します。
2. **Check Input Level (2s)** の間に演奏し、クリッピングを避けます。PiPedal 連携有効時に PiPedal が稼働中であれば、一時停止して確認後に再開します。
3. **Start Session** を押します。Guided では必要に応じて **Wait**（1s〜10s）と **Note**（2s / 3s）を調整し、指定された位置を **Record 1 Note** または **Start Auto** で録音します。必要なら録り直せます。
4. 名前、役割、ピックアップを確認し、**Save Profile** を押します（セッションで PiPedal を一時停止した場合は再開を確認します）。Library の **Edit** からリネーム、Source/Target の移動、削除ができます（変更・削除すると参照元のプリセットやプロジェクトから読み込めなくなる場合があります）。

## Inspect からの IR 出力

Source と Target を選び、**Generate & Inspect IR** で特性を確認してから **Export IR** を押します。表示中の結果を選択したサンプルレートと元のタップ数で、モノラル 32-bit Float WAV として保存します。設定を変更したら再生成してください。Gain Safety が拒否した IR は保存できません。

グラフと WAV には Mix Mode と Weight が反映されます。L1 Norm と Peak Tap は、従来どおり Gain Safety 適用後、Blend 前の値です。

## 録音と復旧

Retry で位置を選び直しても、新しい録音が合格するまで前回の合格テイクが残ります。Classic でも再録音に失敗した場合は前の有効なテイクを保持します。Classic には、設定したサンプルレートとチャンネル数に一致する 2～80 秒の WAV が必要です。

同じ録音環境では Studio を 1 つだけ起動してください。手動起動と systemd で同じプロファイルディレクトリを使い、その中の `.resomatcha-studio.lock` は削除しないでください。ディレクトリが異なる場合は、両方の `RESOMATCHA_STUDIO_LOCK_FILE` に同じ絶対パスを指定します。保存先は信頼できるユーザーだけが書き込める場所にしてください。終了時にカーネルがロックを解放します。

サービスは `/var/lib/resomatcha-studio/paused.json`、手動起動は `~/.local/state/resomatcha-studio/paused.json` を使います。録音中に復旧マーカーを削除しないでください。異常終了時は同じ起動方法で再起動し、PiPedal の復帰を確認します。

ヘッダーに `PiPedal: Unknown`、`PiPedal: Resume Failed`、`PiPedal: Recovery Error` が表示された場合は、以下を確認してください。
1. `systemctl status pipedald`、`journalctl -u pipedald -n 50 --no-pager`、`journalctl -u resomatcha-studio -n 50 --no-pager` で原因を確認します。`pipedald.service` が `failed` 状態のとき、Studio は `PiPedal: Unknown` として直接 ALSA 録音を拒否し、自動リセットは行いません。原因を解消したうえで、必要な場合のみ手動で `sudo systemctl reset-failed pipedald && sudo systemctl start pipedald` を実行してください。
2. 録音中でないことを確認してから `paused.json` の状態を確認します。
3. 未解決の復旧マーカーが残ったまま `pipedald` が停止している場合、新規録音時に PiPedal を自動起動せず拒否します。`sudo systemctl start pipedald && systemctl is-active pipedald` で起動したうえで `sudo systemctl restart resomatcha-studio` を実行し、正常な復旧マーカーが自動消去されることを確認します。
4. ログでマーカーの破損・非通常ファイル・読取不能が報告された場合のみ、録音中でないことと `pipedald` の稼働状態を確認したうえで破損マーカーを取り除き、Studio を再起動してください。

共有 CLI、復旧、更新、削除については[導入ガイド](../docs/INSTALL.ja.md)を参照してください。

## API クライアント

更新後は Studio を再読み込みしてください。既存の録音セッションを変更するリクエストには、開始時に受け取った `session_id` を `X-ResoMatcha-Session` ヘッダーに指定します。未指定または不一致の場合は HTTP 409 が返ります。状態を再取得し、操作対象を確認してください。ID は古い操作の誤適用を防ぐもので、認証機能はありません。アップロードは同時に 1 件までです。HTTP 429 が返ったら実行中の処理が終わってから再試行してください。
