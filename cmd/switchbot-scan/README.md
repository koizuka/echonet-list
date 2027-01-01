# SwitchBot BLE 受信調査（#1099）

Linux で BlueZ の hci0 が有効な状態（`bluetoothctl show` で Powered が yes）で、リポジトリ直下から実行する。システム D-Bus 経由で BlueZ の探索を開始できる権限が必要。ペアリング、クラウド認証、echonet-list の起動は不要。

```sh
go run ./cmd/switchbot-scan -duration 60s
```

既定は30秒。終了時または Ctrl+C で、探索中に受信した機器ごとの最新値を表示する。設置場所と照合するときだけ `-addresses` を追加する。アドレスを含む出力の公開は避ける。

- [SwitchBot の広告仕様](https://github.com/OpenWonderLabs/SwitchBotAPI-BLE/blob/latest/devicetypes/meter.md) に従い、温度（℃）、相対湿度（%）、電池残量（%）、RSSI（dBm）を表示する。欠測は `-`。RSSI は平均値ではない。
- Service Data（FD3D）または Manufacturer Data（0969）がある機器を候補とする。機種を判別できない広告は Unknown。候補数は所有機器の台数を示すものではない。
- 一覧に出ない場合も圏外とは限らない。受信時間を延ばし、扉の開閉など条件を変えて比較する。
