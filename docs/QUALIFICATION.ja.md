# 実機検証

[English](QUALIFICATION.md) · 日本語

以下のビルド手順にはソース版が必要です。

[ビルドと完全検証に必要なパッケージ](BUILD.ja.md#前提パッケージ)を導入し、空のビルドディレクトリを使います。出力先は実行ごとに変更します。

### 通常開発・実機性能確認用ビルド

正式な Debian 配布パッケージを生成しない一般的な Linux 検証、数値検証、実機性能確認では、通常の CMake Release ビルドを使用します。

```sh
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release \
  -DRESOMATCHA_REQUIRE_LV2_SDK=ON -DRESOMATCHA_FULL_VALIDATION=ON
cmake --build build -j2
python3 tools/qualify.py --build build --output qualification
```

### 正式な Debian 13 配布向け qualification ビルド

正式な Debian 配布パッケージ検証では、`.deb` 内のコンパイル済み ELF コード／データ領域（`SHF_ALLOC`）と qualification 済みバイナリの一致を厳密に照合します。`debian/rules` は `dpkg-buildflags` による hardening・reproducible フラグを適用するため、通常の CMake Release ビルドの証跡は正式 `.deb` 照合で意図的に拒否されます。

正式な Debian 13 向け `.deb` 生成に用いる qualification では、共通構成スクリプト `tools/configure-debian-qual.sh` を使用して `debian/rules` と同じビルド条件でビルドしてください（`dpkg-dev` と、`PATH`・`/usr/local/go/bin/go`・または `--go /path/to/go` でオフライン利用可能な Go 1.27.5 以上が必要です）。

```sh
bash tools/configure-debian-qual.sh --build build-deb-qual
cmake --build build-deb-qual -j2
python3 tools/qualify.py --build build-deb-qual --output qualification-deb
```

通常開発テスト（既定の `-DRESOMATCHA_FULL_VALIDATION=OFF`）では、C++、Go 単体・互換、CLI、Studio API、直接録音 API、音声制御ヘルパー、インストール試験をすべて Python なしで実行します。Library の試験は `-L Library`、Go 統合試験は `-L Integration` で単独実行できます。正式な qualification には `-DRESOMATCHA_FULL_VALIDATION=ON` が必要です。これにより独立した Python/NumPy/SciPy 数値検証、RDFLib メタデータ検証、パッケージ検証が組み込まれ、依存や試験の欠落時は明示的に失敗します。必須試験の未登録や登録済み試験の実行漏れがあると判定に失敗します。

report.json、コマンドログ、rt.csv、rt_extended.csv、host_rt.csv を確認します。PASS は自動試験の結果です。over_budget は処理時間がフレーム数をサンプルレートで割った時間を超えた回数です。合成試験には実際の音声機器や Worker の並行負荷は含まれません。

## ホストでの確認

- プラグイン URI、21ポート、プロファイル選択、グラフ更新を確認します。無効なパスからの復帰も試します。
- Ready の後に保存し、再起動後の音を比較します。読み込み失敗時に既存のプリセットが上書きされないことを確認します。
- [DI テスト](REAL_DI_VALIDATION.ja.md)を行い、録音完了時とキャンセル時の音声復帰を確認します。対応するレートとバッファサイズで[実測](PERFORMANCE.ja.md)します。
- バックアップで[旧版に戻し](INSTALL.ja.md)、以前のプリセットを開きます。

## 配布物の作成

ソースのルートで未使用の出力先を指定します。1行目はソース ZIP とチェックサムを作成します。2行目では上記の `build-deb-qual` から得た合格済み qualification 記録（`qualification-deb/report.json`）を条件に、Debian 13 向け `.deb` パッケージと正式なフルインストール用アーカイブを生成します。対象アーキテクチャごとにビルドしてください。

```sh
python3 tools/package.py --output dist/source
bash tools/build-deb.sh --output dist/deb --source \
  --release --qualification-report qualification-deb/report.json
bash tests/verify-deb.sh --deb-dir dist/deb
```

Go 1.27.5 以上が `PATH` や `/usr/local/go/bin/go` にない場合は `GO_EXECUTABLE=/path/to/go` を指定します。`tools/build-deb.sh` は一時ステージング領域で全成果物を生成・検証し、合格後にのみ `--output` へ配置するため、検証失敗時に正式名称の配布物は残りません。

ファイルを追加・削除したら `tools/source-files.txt` も更新します。ソース ZIP の作成時にバージョンと文書内のリンクを確認します。正式な Debian 配布アーカイブには自動 qualification の全項目合格が必要で、`tools/package.py --verify-deb-release` による ELF アーキテクチャ、ELF 割り当て領域（`SHF_ALLOC`）一致、SHA-256、ソースダイジェスト一致、ファイル非重複、反復測定 CSV の完全性検証を通過する必要があります。`--release --qualification-report` を指定しないビルドは検証用の `-unqualified.tar.gz` として区別されます。どちらのコマンドも外部への公開は行いません。

## 正式版の公開

GitHub のタグルールセットで `v*` タグの作成・更新・削除をリリース担当者に限定します。レビュー済みの版に一致する保護タグ（例 `v1.0.0`）を push します。保護されていないタグでは `attest` ジョブがスキップされます。

全ジョブの合格後、同じ実行の `release-assets` を展開します。全ファイルの[来歴を検証](INSTALL.ja.md)し、`sha256sum -c *-SHA256SUMS.txt` を実行します。ソース ZIP、両アーキテクチャの `.deb` パッケージとフルインストール用アーカイブ、統合チェックサムを変更せずにリリースに添付します。ジョブがスキップされた場合や検証に失敗した場合は公開を中止してください。ワークフローは GitHub Release を自動公開しません。

## 反復測定

上記の Release ビルド後に実行します。出力名は毎回新しくしてください。

```sh
python3 tools/qualify.py --build build --output qualification-device --repeat 3 --archive
```

CTest、メタデータ検査、通常1回、拡張3回、ホスト試験を実行します。全回の合格が必要です。時間超過時にも非公開の記録 `qualification-device.tar.gz` を保存します。共有前にパスや環境情報を確認してください。前後の JSON に取得可能な周波数（kHz）と温度（千分の一℃）を記録します。イベント CSV は超過ブロック番号（0始まり）と FFT 境界を示します。summary のページフォルトとコンテキスト切替は条件全体の値です。host_rt.stderr は Worker 単独の時間、worker_large.log はハッシュ付き位置別ターゲット2件の交互切替時間です。最初の2回でキャッシュを作成します。

`python3 tools/generate_examples.py` で両サンプルを検証できます。`--output new-examples` を付けると新規ディレクトリに再生成します。

## Studio と Worker の検証

CTest はリポジトリルートで `go test ./...` を実行します。Linux x86-64 の必須 CI ジョブで Go 1.27.5 の `go test -race ./...` を別途実行します。配布ジョブにはその合格が必要です。実機の通常検証だけでは競合検出の合格を示せません。

`--worker-dir DIR` に既存の書き込み可能なディレクトリを指定すると、大容量の合成プロファイルをそこに作成します。検証後に単独で比較する場合は、両方の空き容量を確認して Linux のソースルートで実行してください。

```sh
mkdir -p worker-storage
RESOMATCHA_WORKER_TIMING=1 RESOMATCHA_WORKER_DIR=/dev/shm build/resomatcha-prepared-cache-test
RESOMATCHA_WORKER_TIMING=1 RESOMATCHA_WORKER_DIR="$PWD/worker-storage" build/resomatcha-prepared-cache-test
```

worker_large.log または上記の出力を比較します。単位はマイクロ秒です。digest_read は検証中の read、hash はその読み込みを除いたファイル準備と SHA-256、parse はストリーム入力を含む解析・集計・診断、ir はバンクと応答曲線を含む IR 生成、cache はハッシュ照合を除いた準備済みデータの検索・コピーです。総時間にはその他の処理も含みます。生成直後のファイルには OS キャッシュが効き得ます。使用したファイルシステムも記録してください。配布前に現行ツールで再検証してください。イベントを含む全測定 CSV の保持と一致が必要です。
