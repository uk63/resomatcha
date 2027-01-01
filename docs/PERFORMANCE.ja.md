# 性能測定

[English](PERFORMANCE.md) · 日本語

以下のビルド手順にはソース版が必要です。

[ビルドと完全検証に必要なパッケージ](INSTALL.ja.md#ソースからのビルド)を導入し、演奏していないときに `bash tools/check-performance.sh` を実行します。専用ディレクトリでビルドし、結果をアーカイブに保存します。実測時は PiPedal を起動し、別の端末を使います。

## 動作中の測定

各試験の前に PiPedal で対象の構成を選びます。例では同じ機器で 48 kHz、64 フレームに揃えます。測定ツールは音声設定を変更しません。ログの読み取りに権限が必要な場合は `--sudo-journal` を使います。

```bash
python3 tools/check-live.py --diagnose --sudo-journal
python3 tools/check-live.py --chain empty --frames 64 --seconds 120 --sudo-journal
python3 tools/check-live.py --chain resomatcha-nam-cab --frames 64 --seconds 1800 --sudo-journal
python3 tools/compare-live.py live-results-*.tar.gz
```

空のボードで測定し、次に ResoMatcha、NAM、キャビネットを使います。NAM モデル、累積 XRUN を確認した画面名やコマンド、前後の値、音切れの有無、プリセット切替回数を記録します。不明な項目は空欄にします。切替時刻を控えると CPU 負荷のピークと照合できます。

## 結果の読み方

各アーカイブには report.json と samples.csv が含まれます。CPU は pipedald の全スレッドを約5秒間隔で集計し、1コアを100%とします。音声再起動時はカウンターの前後比較が無効です。ログの復旧件数だけでは XRUN の有無を断定できません。共有前にローカルパスを確認してください。

## プロファイル切替の計測

Release ビルド後に次を実行します。インストールは不要です。新しい出力先を使ってください。

```bash
RESOMATCHA_WORKER_TIMING=1 build/resomatcha-qualification-host build/ResoMatcha.lv2/resomatcha.so 24 > host.csv 2> worker.csv
```

48 kHz、32・64・128 フレームごとにインスタンスを作成し、合成した2つのプロファイルを Reference モードで交互に選びます。各条件で最初のターゲットは準備済みです。worker.csv の switch=1 は別ターゲットの初回生成、2以降は再選択です。wall_us は経過時間、cpu_us はスレッドの CPU 時間です。実機の音声出力や NAM は含みません。host.csv は音声コールバックの別計測です。

各インスタンスで直近4件のフィルターと周波数応答を保持します。初回や設定変更時は生成が必要です。再選択時もファイルの確認を行うため、サイズやストレージにより所要時間が変わります。
