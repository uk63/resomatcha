# DI 録音テスト

[English](REAL_DI_VALIDATION.md) · 日本語

モニター音量を下げ、Hi-Z 入力で原音を録音します。ゲイン、レート、ピックアップ設定を記録し、エフェクトと正規化を切ります。クリッピングを避け、モノラル 48 kHz の WAV を使います。試聴用に別テイクも録音します。

Classic では最初の音の前に0.5秒以上、最後のアタック後に1.2秒以上残します。Guided では最低音弦から各弦の開放音順に進め、冒頭の無音0.5秒を含めて1音3秒ずつ録音します。

```sh
build/resomatcha capture classic source.wav -o source.gtprofile --instrument guitar-6 --pickup bridge
build/resomatcha capture classic target.wav -o target.gtprofile --instrument guitar-6 --pickup bridge
build/resomatcha ir source.gtprofile target.gtprofile -o converted-ir.wav --algorithm enhanced --rate 48000 --gain-safety reject --max-correction 12
build/resomatcha capture guided -o bass.gtprofile --instrument bass-5-half-down take-{01..45}.wav
```

6弦・7弦ギターの標準と半音下げ、4弦ベースの標準、5弦ベースの半音下げで試します。同じ楽器で複数回録音してばらつきを確認し、別テイクで音色と音量を比較します。既存のプリセットを保護するため毎回新しいファイル名を使います。
