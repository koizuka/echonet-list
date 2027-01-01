# SwitchBot BLE 受信調査（#1099）

Linux で BlueZ の hci0 が有効な状態（`bluetoothctl show` で Powered が yes）で、リポジトリ直下から実行する。システム D-Bus 経由で BlueZ の探索を開始できる権限が必要。ペアリング、クラウド認証、echonet-list の起動は不要。

```sh
go run ./cmd/switchbot-scan -duration 60s
```

既定は30秒。終了時または Ctrl+C で、探索中に受信した機器ごとの最新値を表示する。設置場所と照合するときだけ `-addresses` を追加する。アドレスを含む出力の公開は避ける。

- [SwitchBot の広告仕様](https://github.com/OpenWonderLabs/SwitchBotAPI-BLE/blob/latest/devicetypes/meter.md) に従い、温度（℃）、相対湿度（%）、電池残量（%）、RSSI（dBm）を表示する。欠測は `-`。RSSI は平均値ではない。
- Service Data（FD3D）または Manufacturer Data（0969）がある機器を候補とする。機種を判別できない広告は Unknown。候補数は所有機器の台数を示すものではない。
- 一覧に出ない場合も圏外とは限らない。受信時間を延ばし、扉の開閉など条件を変えて比較する。

## 受信間隔を調べる

```sh
go run ./cmd/switchbot-scan -duration 10m
```

| 列 | 意味 |
| --- | --- |
| EVENTS | 対象の広告データを含む BlueZ 通知の数。RSSI だけの更新は除外 |
| FIRST(s) | スキャン開始から最初の通知までの秒数 |
| MAX(s) | 隣り合う通知の最大間隔（秒）。1回しか受信していない場合は `-` |
| TAIL(s) | 最後の通知からスキャン終了までの秒数 |

BlueZ が同じ広告を複数の通知に分けることがある。通知数は無線パケット数や測定値の更新回数とは一致しない。開始前・終了後の受信状況は分からないため、両端の空白は MAX に含めていない。期間中に一度も検出できなかった機器は出力されない。

Service Data が届かず機種を識別できない場合、通常の温湿度計と確認済みの1台に限り `-meter AA:BB:CC:DD:EE:FF` で Manufacturer Data の温湿度を表示できる。機種は Unknown、電池は `-` と表示する。メーカーIDは他の製品も共用するため、機種が不明な機器には指定しない。Hub 2 はデータの位置が異なるため、機種を識別できる Service Data が必要。引数はシェルの履歴に残ることがある。
