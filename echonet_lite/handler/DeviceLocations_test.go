package handler

import (
	"bytes"
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/network"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const (
	locUnspecified = byte(0x00)
	locKitchen1    = byte(0x19)
	locDining      = byte(0x10)
)

// locationFakeDevice は、設置場所だけを持つ機器の代役
type locationFakeDevice struct {
	mu         sync.Mutex
	session    *Session
	location   byte
	sets       []byte // 受信した SET の値
	ignoreSets bool   // SET に成功と答えるが、値は変えない
	dropSets   bool   // SET に応答しない
	dropValue  byte   // この値の SET にだけ応答しない（0 なら無効）
	refuseSets bool   // SET を拒否する（SetC_SNA）
}

func (f *locationFakeDevice) send(ip net.IP, msg *echonet_lite.ECHONETLiteMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	resp := &echonet_lite.ECHONETLiteMessage{TID: msg.TID, SEOJ: msg.DEOJ, DEOJ: msg.SEOJ}
	for _, p := range msg.Properties {
		if msg.ESV == echonet_lite.ESVSetC {
			f.sets = append(f.sets, p.EDT[0])
			if f.dropSets || (f.dropValue != 0 && p.EDT[0] == f.dropValue) {
				return nil
			}
			if f.refuseSets {
				resp.ESV = echonet_lite.ESVSetC_SNA
				resp.Properties = append(resp.Properties, p)
				continue
			}
			if !f.ignoreSets {
				f.location = p.EDT[0]
			}
			resp.ESV = echonet_lite.ESVSet_Res
			resp.Properties = append(resp.Properties, Property{EPC: p.EPC})
		} else {
			resp.ESV = echonet_lite.ESVGet_Res
			resp.Properties = append(resp.Properties, Property{EPC: p.EPC, EDT: []byte{f.location}})
		}
	}
	go func() {
		f.session.mu.RLock()
		entry, ok := f.session.dispatchTable[MakeKey(resp)]
		f.session.mu.RUnlock()
		if ok {
			_, _ = entry.Callback(ip, resp)
		}
	}()
	return nil
}

func (f *locationFakeDevice) setLocation(b byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.location = b
}

func (f *locationFakeDevice) setCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sets)
}

type locationFixture struct {
	*testing.T
	h      *CommunicationHandler
	data   *DataManagementHandler
	fake   *locationFakeDevice
	device IPAndEOJ
	file   string
}

func newLocationFixture(t *testing.T) *locationFixture {
	t.Helper()
	t.Chdir(t.TempDir()) // SaveDeviceInfo がカレントディレクトリに書くため
	s, _ := newRetryTestSession(t, 0)
	fake := &locationFakeDevice{session: s}
	s.sendHook = fake.send

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	core := NewHandlerCore(ctx, cancel, false)
	data := NewDataManagementHandler(NewDevices(), NewDeviceAliases(), NewDeviceGroups(), NewLocationSettings(), NewMemoryDeviceHistoryStore(DefaultHistoryOptions()), core)

	file := filepath.Join(t.TempDir(), "device_locations.json")
	h := &CommunicationHandler{
		session: s, ctx: ctx, dataAccessor: data, notifier: core,
		deviceLocations: NewDeviceLocations(file),
		localDevices:    DeviceProperties{echonet_lite.NodeProfileObject: EPCPropertyMap{}},
	}
	data.SetHookProcessor(h)
	t.Cleanup(h.locationRestores.Wait)

	f := &locationFixture{T: t, h: h, data: data, fake: fake, file: file}
	f.device = f.addDevice("192.0.2.83")
	return f
}

// addDevice は、同じ識別番号を持つ冷蔵庫を指定の IP に登録する
func (f *locationFixture) addDevice(ip string) IPAndEOJ {
	device := IPAndEOJ{IP: net.ParseIP(ip), EOJ: echonet_lite.MakeEOJ(echonet_lite.Refrigerator_ClassCode, 1)}
	id := echonet_lite.IdentificationNumber{ManufacturerCode: []byte{0, 0, 5}, UniqueIdentifier: bytes.Repeat([]byte{7}, 13)}
	npo := IPAndEOJ{IP: device.IP, EOJ: echonet_lite.NodeProfileObject}
	f.data.devices.RegisterProperty(npo, *id.Property(), time.Now())
	setMap := make(PropertyMap)
	setMap.Set(echonet_lite.EPCInstallationLocation)
	f.data.devices.RegisterProperty(device, Property{EPC: echonet_lite.EPCSetPropertyMap, EDT: setMap.Encode()}, time.Now())
	return device
}

func (f *locationFixture) userSets(b byte) {
	f.Helper()
	if _, err := f.h.SetProperties(f.device, Properties{{EPC: echonet_lite.EPCInstallationLocation, EDT: []byte{b}}}); err != nil {
		f.Fatal(err)
	}
}

func (f *locationFixture) poll() {
	f.Helper()
	if _, err := f.h.GetProperties(f.device, []EPCType{echonet_lite.EPCInstallationLocation}, true); err != nil {
		f.Fatal(err)
	}
}

func (f *locationFixture) current() byte {
	p, ok := f.data.GetProperty(f.device, echonet_lite.EPCInstallationLocation)
	if !ok {
		return 0xfe
	}
	return p.EDT[0]
}

func (f *locationFixture) assertNoMoreSets(want int) {
	f.Helper()
	f.h.locationRestores.Wait()
	if got := f.fake.setCount(); got != want {
		f.Fatalf("SET の送信回数 = %d, want %d", got, want)
	}
}

func TestDeviceLocations_RestoresWhenDeviceForgets(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)

	f.fake.setLocation(locUnspecified) // 機器側で初期化された
	f.poll()

	waitUntil(t, func() bool { return f.current() == locKitchen1 })
	f.assertNoMoreSets(2)
}

func TestDeviceLocations_RestoresOnInf(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.setLocation(locUnspecified)
	f.h.session.conn = &network.UDPConnection{} // 送信元が自分自身かの判定にだけ使われる

	msg := &echonet_lite.ECHONETLiteMessage{
		SEOJ: f.device.EOJ, DEOJ: echonet_lite.NodeProfileObject, ESV: echonet_lite.ESVINF,
		Properties: Properties{{EPC: echonet_lite.EPCInstallationLocation, EDT: []byte{locUnspecified}}},
	}
	if err := f.h.onInfMessage(f.device.IP, msg); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool { return f.fake.setCount() == 2 && f.current() == locKitchen1 })
}

func TestDeviceLocations_NoRestoreWithoutUserSetting(t *testing.T) {
	f := newLocationFixture(t)
	f.fake.setLocation(locKitchen1)
	f.poll()
	f.fake.setLocation(locUnspecified)
	f.poll()
	f.assertNoMoreSets(0)
}

func TestDeviceLocations_UserClearsLocation(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.userSets(locUnspecified)
	f.poll()
	f.assertNoMoreSets(2)
}

// 別のアプリで変えた場所は上書きせず、以後はその場所を復元する
func TestDeviceLocations_FollowsChangeMadeElsewhere(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.setLocation(locDining)
	f.poll()
	f.assertNoMoreSets(1)

	f.fake.setLocation(locUnspecified)
	f.poll()
	waitUntil(t, func() bool { return f.current() == locDining })
}

// 別のアプリで「未定」にされた場合も、古い場所を復元しない
func TestDeviceLocations_ForgetsWhenUndetermined(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.setLocation(0xff)
	f.poll()
	f.fake.setLocation(locUnspecified)
	f.poll()
	f.assertNoMoreSets(1)
}

// 値のない不正な報告では、記憶を消さない
func TestDeviceLocations_IgnoresEmptyReport(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.h.restoreLocationIfForgotten(f.device, Properties{{EPC: echonet_lite.EPCInstallationLocation}})
	f.fake.setLocation(locUnspecified)
	f.poll()
	waitUntil(t, func() bool { return f.current() == locKitchen1 })
}

// 再設定の再送中にユーザーが場所を変えたら、そのあとに古い場所を送らない
func TestDeviceLocations_UserChangeDuringRestoreWins(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.mu.Lock()
	f.fake.location, f.fake.dropValue = locUnspecified, locKitchen1
	f.fake.mu.Unlock()
	f.poll()
	waitUntil(t, func() bool { return f.fake.setCount() >= 2 }) // 再設定の送信が始まった

	f.userSets(locDining)
	f.h.locationRestores.Wait()

	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	if last := f.fake.sets[len(f.fake.sets)-1]; last != locDining {
		t.Errorf("最後に送った場所 = %02X, want %02X", last, locDining)
	}
}

// 拒否された再設定を成功として登録しない
func TestDeviceLocations_RefusedRestoreIsNotRegistered(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.mu.Lock()
	f.fake.location, f.fake.refuseSets = locUnspecified, true
	f.fake.mu.Unlock()
	f.poll()
	f.assertNoMoreSets(2)
	if got := f.current(); got != locUnspecified {
		t.Errorf("拒否されたのに設置場所が %02X になっている", got)
	}
}

// 成功と答えながら反映しない機器に、取得のたびに送り続けない
func TestDeviceLocations_LimitsRepeatedRestore(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)
	f.fake.mu.Lock()
	f.fake.location, f.fake.ignoreSets = locUnspecified, true
	f.fake.mu.Unlock()

	f.poll()
	waitUntil(t, func() bool { return f.fake.setCount() == 2 })
	for range 3 {
		f.poll()
	}
	f.assertNoMoreSets(2)
}

// SET が失敗しても、間隔を空けた次の機会に再び試す
func TestDeviceLocations_RetriesAfterInterval(t *testing.T) {
	f := newLocationFixture(t)
	now := time.Now()
	var mu sync.Mutex
	f.h.deviceLocations.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	f.userSets(locKitchen1)
	f.fake.mu.Lock()
	f.fake.location, f.fake.dropSets = locUnspecified, true
	f.fake.mu.Unlock()
	f.poll()
	waitUntil(t, func() bool { return f.fake.setCount() >= 2 })
	f.h.locationRestores.Wait() // 失敗が確定するまで

	f.fake.mu.Lock()
	f.fake.dropSets = false
	f.fake.mu.Unlock()
	mu.Lock()
	now = now.Add(locationRestoreInterval)
	mu.Unlock()
	f.poll()
	waitUntil(t, func() bool { return f.current() == locKitchen1 })
}

// サーバーの再起動と IP アドレスの変更をまたいでも復元できる
func TestDeviceLocations_SurvivesRestartAndIPChange(t *testing.T) {
	f := newLocationFixture(t)
	f.userSets(locKitchen1)

	reloaded := NewDeviceLocations(f.file)
	if err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	f.h.deviceLocations = reloaded
	f.device = f.addDevice("192.0.2.84")
	f.fake.setLocation(locUnspecified)
	f.poll()
	waitUntil(t, func() bool { return f.current() == locKitchen1 })
}

func TestDeviceLocations_Load(t *testing.T) {
	file := filepath.Join(t.TempDir(), "device_locations.json")
	if err := NewDeviceLocations(file).Load(); err != nil {
		t.Errorf("ファイルがない場合はエラーにしない: %v", err)
	}
	if err := os.WriteFile(file, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := NewDeviceLocations(file).Load(); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("壊れたファイルはエラーにする: %v", err)
	}
}
