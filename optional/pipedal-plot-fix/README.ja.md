# PiPedal のグラフ更新（任意）

[English](README.md) · 日本語

Source や Target の変更後に周波数応答グラフの更新が遅れる場合だけ使用します。すべての端末に配信される PiPedal の Web ファイルを変更します。プロジェクト直下で実行してください。

## 互換性の確認

```sh
python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py check
```

- **PATCHED** は適用済みです。再適用は不要です。
- **READY** はファイル検査に合格した状態です。適用後に画面の動作を確認してください。
- **POSSIBLE_NATIVE_SUPPORT** が出たら標準の画面で更新を確認します。エラー時は適用を中止してください。

## 適用

READY を確認し、演奏やパッケージ更新をしていないときに適用します。キャッシュを無視して再読み込みし、両方のプロファイル選択を試します。

```sh
sudo python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py apply
python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py check
```

## 復元

PiPedal の更新前や画面に不具合があるときに復元します。`/var/backups/resomatcha-plot/` のバックアップは保管してください。一致するものがない場合は使用中の PiPedal パッケージから Web ファイルを復元します。

```sh
sudo python3 -I optional/pipedal-plot-fix/resomatcha-plot-fix.py restore
```
