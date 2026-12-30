package handler

import (
	"bytes"
	"echonet-list/echonet_lite"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	// DeviceLocationsFileName は、ユーザーが設定した設置場所を保存するファイル名
	DeviceLocationsFileName = "device_locations.json"
	// locationRestoreInterval は、同じ機器の設置場所を再設定する最短間隔（再起動するとリセットされる）。
	// 成功と答えながら反映しない機器に、取得のたびに送り続けるのを防ぐ
	locationRestoreInterval = 5 * time.Minute
)

// DeviceLocations は、ユーザーが設定した設置場所(0x81)を機器ごとに記憶する。
// 通信の復帰時に設置場所を「未指定」へ初期化してしまう機器に、元の値を再設定するために使う。
// IP アドレスが変わっても引き継げるよう、IDString をキーにする
type DeviceLocations struct {
	mu          sync.Mutex
	file        string
	locations   map[IDString][]byte
	lastRestore map[IDString]time.Time
	now         func() time.Time
	setLocks    sync.Map // 機器のキー -> *sync.Mutex
}

// NewDeviceLocations は、file に保存する DeviceLocations を作成する
func NewDeviceLocations(file string) *DeviceLocations {
	return &DeviceLocations{
		file:        file,
		locations:   make(map[IDString][]byte),
		lastRestore: make(map[IDString]time.Time),
		now:         time.Now,
	}
}

// Load は、保存済みの設置場所を読み込む。ファイルがなければ何もしない
func (l *DeviceLocations) Load() error {
	data, err := os.ReadFile(l.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	locations := make(map[IDString][]byte)
	if err := json.Unmarshal(data, &locations); err != nil {
		return fmt.Errorf("%s の解析に失敗: %w", l.file, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.locations = make(map[IDString][]byte, len(locations))
	maps.Copy(l.locations, locations)
	return nil
}

// save は記憶をファイルに書く。書き込み中に停止しても壊れないよう、別名で書いてから置き換える。
// l.mu を取得した状態で呼ぶこと
func (l *DeviceLocations) save() {
	if err := l.writeFile(); err != nil {
		slog.Warn("設置場所の記憶の保存に失敗", "file", l.file, "err", err)
	}
}

func (l *DeviceLocations) writeFile() error {
	data, err := json.MarshalIndent(l.locations, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.file), filepath.Base(l.file)+".tmp*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // 置き換えに成功していれば、もう存在しない
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), l.file)
}

// SetByUser は、ユーザーの操作で設定された設置場所を記憶する。場所を示さない値なら記憶を消す
func (l *DeviceLocations) SetByUser(id IDString, edt []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	current, exists := l.locations[id]
	if isSpecificLocation(edt) {
		if exists && bytes.Equal(current, edt) {
			return
		}
		l.locations[id] = slices.Clone(edt)
	} else {
		if !exists {
			return
		}
		delete(l.locations, id)
	}
	l.save()
}

// Observe は、機器が報告した設置場所を受け取り、再設定が必要ならその値を返す。
// 別の場所が報告された場合は、ほかのアプリなどで変更されたとみなして記憶を合わせる
func (l *DeviceLocations) Observe(id IDString, edt []byte) ([]byte, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	remembered, ok := l.locations[id]
	if !ok {
		return nil, false
	}
	if isSpecificLocation(edt) {
		if !bytes.Equal(remembered, edt) {
			l.locations[id] = slices.Clone(edt)
			l.save()
		}
		return nil, false
	}
	if len(edt) == 0 {
		return nil, false // 値のない不正な報告は無視する
	}
	if !isUnspecifiedLocation(edt) {
		// ほかのアプリなどで「未定」にされた。意図した変更とみなし、古い場所を復元しない
		delete(l.locations, id)
		l.save()
		return nil, false
	}
	now := l.now()
	if last, ok := l.lastRestore[id]; ok && now.Sub(last) < locationRestoreInterval {
		return nil, false
	}
	l.lastRestore[id] = now
	return slices.Clone(remembered), true
}

// remembers は、記憶している設置場所が edt のままかを返す
func (l *DeviceLocations) remembers(id IDString, edt []byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	current, ok := l.locations[id]
	return ok && bytes.Equal(current, edt)
}

// lockDevice は、同じ機器への設置場所の SET を直列化する。
// 再設定の再送が、あとから行われたユーザーの変更を上書きするのを防ぐ
func (l *DeviceLocations) lockDevice(device IPAndEOJ) (unlock func()) {
	v, _ := l.setLocks.LoadOrStore(device.Key(), &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

// isUnspecifiedLocation は「未指定」(0x00)かを返す
func isUnspecifiedLocation(edt []byte) bool {
	return len(edt) == 1 && edt[0] == 0x00
}

// isSpecificLocation は、具体的な場所を示す値かを返す（未指定と未定(0xFF)は含まない）
func isSpecificLocation(edt []byte) bool {
	return len(edt) > 0 && !isUnspecifiedLocation(edt) && !(len(edt) == 1 && edt[0] == 0xff)
}

// rememberUserLocation は、ユーザーの SET が成功したプロパティに設置場所があれば記憶する
func (h *CommunicationHandler) rememberUserLocation(device IPAndEOJ, properties Properties) {
	if h.deviceLocations == nil {
		return
	}
	prop, ok := properties.FindEPC(echonet_lite.EPCInstallationLocation)
	if !ok {
		return
	}
	id := h.dataAccessor.GetIDString(device)
	if id == "" {
		slog.Warn("識別番号が不明なため、設置場所を記憶できません", "device", device.Specifier())
		return
	}
	h.deviceLocations.SetByUser(id, prop.EDT)
}

// restoreLocationIfForgotten は、機器が設置場所を「未指定」と報告したとき、記憶した値を再設定する
func (h *CommunicationHandler) restoreLocationIfForgotten(device IPAndEOJ, properties Properties) {
	if h.deviceLocations == nil {
		return
	}
	prop, ok := properties.FindEPC(echonet_lite.EPCInstallationLocation)
	if !ok {
		return
	}
	id := h.dataAccessor.GetIDString(device)
	if id == "" {
		return
	}
	edt, ok := h.deviceLocations.Observe(id, prop.EDT)
	if !ok {
		return
	}

	// 受信処理の中から呼ばれるので、応答待ちで受信を止めないよう別の goroutine で送る
	h.locationRestores.Go(func() {
		defer h.deviceLocations.lockDevice(device)()
		if !h.deviceLocations.remembers(id, edt) {
			return // 待っている間にユーザーが変更した
		}
		restore := Property{EPC: echonet_lite.EPCInstallationLocation, EDT: edt}
		location := restore.EDTString(device.EOJ.ClassCode())
		name := h.dataAccessor.DeviceStringWithAlias(device)
		slog.Info("設置場所が未指定に戻ったため再設定します", "device", name, "location", location)
		result, err := h.setProperties(device, Properties{restore}, false)
		if err != nil || len(result.Properties) == 0 {
			slog.Warn("設置場所の再設定に失敗", "device", name, "location", location, "err", err)
		}
	})
}
