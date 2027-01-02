package handler

import (
	"echonet-list/echonet_lite"
	"log/slog"
	"net"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalSensorIsolation(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	d := h.data
	d.RegisterSensors([]byte{2, 1})
	dev := sensorPair(1)[0]
	id := d.GetIDString(dev)
	// A nil session would panic if any of these operations reached UDP.
	c := &CommunicationHandler{dataAccessor: d, ctx: t.Context()}
	if _, err := c.GetProperties(dev, []EPCType{0xe0}, false); err == nil {
		t.Fatal("no sample should be available")
	}
	d.UpdateSensors(1, 201, 33)
	result, err := c.GetProperties(dev, []EPCType{0xe0}, false)
	if err != nil || len(result.Properties) != 1 {
		t.Fatalf("read: %v %v", result, err)
	}
	if _, err := c.SetProperties(dev, result.Properties); err == nil {
		t.Fatal("write accepted")
	}
	if err := c.UpdateProperties(FilterCriteria{}, true); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveDevice(dev); err == nil {
		t.Fatal("configured devices cannot be deleted")
	}
	file := filepath.Join(t.TempDir(), "devices.json")
	other := IPAndEOJ{IP: net.ParseIP("192.0.2.10"), EOJ: echonet_lite.NodeProfileObject}
	d.RegisterDevice(other)
	if err := d.devices.SaveToFile(file); err != nil {
		t.Fatal(err)
	}
	restored := NewDevices()
	if err := restored.LoadFromFile(file); err != nil {
		t.Fatal(err)
	}
	if restored.HasIP(dev.IP) || !restored.IsKnownDevice(other) {
		t.Fatal("wrong devices persisted")
	}
	d.RegisterSensors([]byte{1, 2})
	if d.GetIDString(dev) != id || id == "" {
		t.Fatal("unstable identity")
	}
}

func TestMeterLocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locations.json")
	load := func() (*DataManagementHandler, *CommunicationHandler) {
		h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { h.Close() })
		loc := NewDeviceLocations(path)
		if err := loc.Load(); err != nil {
			t.Fatal(err)
		}
		h.data.sensorLocations = loc
		h.data.RegisterSensors([]byte{1, 2})
		return h.data, &CommunicationHandler{dataAccessor: h.data, deviceLocations: loc}
	}
	d, c := load()
	pair := sensorPair(1)
	set := func(c *CommunicationHandler, dev IPAndEOJ, code byte) {
		if _, err := c.SetProperties(dev, Properties{{EPC: 0x81, EDT: []byte{code}}}); err != nil {
			t.Fatal(err)
		}
	}
	set(c, pair[1], 0x41)
	names := map[byte]MeterInfo{}
	for i := byte(1); i <= 127; i++ {
		names[i] = MeterInfo{Name: "Room"}
	}
	d.SetMeterInfo(names)
	d.SetMeterInfo(map[byte]MeterInfo{127: {Name: "Outside", Hub2: true}})
	if !d.IsHub2(sensorPair(127)[1]) || d.IsHub2(pair[0]) || len(d.SensorUpdates()) != 1 || d.MeterName(sensorPair(127)[0]) != "Outside" {
		t.Fatal("expected a single catalog update")
	}
	d.UpdateSensors(2, 220, 42)
	d.RegisterSensors([]byte{1, 2, 3})
	if d.IsOffline(sensorPair(2)[0]) || !d.IsOffline(pair[0]) || d.MeterName(pair[1]) != "Room" {
		t.Fatal("registration changed availability or name")
	}
	check := func(d *DataManagementHandler, code byte) {
		for _, dev := range pair {
			p, ok := d.GetProperty(dev, 0x81)
			if !ok || p.EDT[0] != code || !d.HasEPCInPropertyMap(dev, SetPropertyMap, 0x81) {
				t.Fatal("location mismatch")
			}
		}
	}
	check(d, 0x41)
	d, c = load()
	check(d, 0x41)
	set(c, pair[0], 0x0a)
	check(d, 0x0a)
	if _, err := c.SetProperties(pair[1], Properties{{EPC: 0x81, EDT: []byte{1}}}); err == nil {
		t.Fatal("reserved value accepted")
	}
	d.ExpireSensors(1)
	d.UpdateSensors(1, 230, 52)
	check(d, 0x0a)
}

func TestMeterProperties(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	d := h.data
	d.RegisterSensors([]byte{1, 2})
	d.UpdateSensors(1, 230, 41)
	check := func(dev IPAndEOJ, fields map[EPCType]int) {
		t.Helper()
		raw, _ := d.GetProperty(dev, 0x9f)
		get := echonet_lite.DecodePropertyMap(raw.EDT)
		for epc, size := range fields {
			p, ok := d.GetProperty(dev, epc)
			if !ok || !get.Has(epc) || len(p.EDT) != size {
				t.Errorf("%v EPC %s missing or invalid", dev, epc)
			}
		}
	}
	for i, dev := range sensorPair(1) {
		check(dev, map[EPCType]int{0x80: 1, 0x81: 1, 0x82: 4, 0x88: 1, 0x8a: 3, 0x9d: 4, 0x9e: 2, 0x9f: 10, 0xe0: 2 - i})
	}
	node := IPAndEOJ{IP: net.ParseIP(sensorNodeAddress), EOJ: echonet_lite.NodeProfileObject}
	check(node, map[EPCType]int{0x80: 1, 0x82: 4, 0x83: 17, 0x8a: 3, 0xd3: 3, 0xd4: 2, 0xd6: 13, 0xd7: 5})
}

type instanceTracker struct {
	DataAccessor
	removed, registered []IPAndEOJ
}

func (m *instanceTracker) SaveDeviceInfo() {}
func (m *instanceTracker) RemoveDevice(dev IPAndEOJ) error {
	m.removed = append(m.removed, dev)
	return nil
}
func (m *instanceTracker) RegisterDevice(dev IPAndEOJ) { m.registered = append(m.registered, dev) }

func TestMeterSnapshot(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	d := h.data
	instances := make([]byte, 43)
	for i := range instances {
		instances[i] = byte(i + 1)
	}
	d.RegisterSensors(instances)
	node := IPAndEOJ{IP: net.ParseIP(sensorNodeAddress), EOJ: echonet_lite.NodeProfileObject}
	count, _ := d.GetProperty(node, 0xd4)
	classes, _ := d.GetProperty(node, 0xd7)
	if count.EDT[1] != 3 || classes.EDT[0] != 2 {
		t.Fatal("D4 includes the node profile, D7 excludes it")
	}
	p, _ := d.GetProperty(node, 0xd6)
	list := echonet_lite.DecodeSelfNodeInstanceListS(p.EDT)
	if list == nil || len(*list) != 84 || p.EDT[0] != 86 {
		t.Fatal("invalid short list")
	}
	tracker := &instanceTracker{DataAccessor: d}
	c := &CommunicationHandler{dataAccessor: tracker}
	all := []IPAndEOJ{}
	for _, n := range instances {
		pair := sensorPair(n)
		all = append(all, pair[:]...)
	}
	require.NoError(t, c.onSelfNodeInstanceListS(node, true, *p))
	require.Empty(t, tracker.removed)
	require.ElementsMatch(t, append([]IPAndEOJ{node}, all[:84]...), tracker.registered)

	tracker.registered = nil
	chunk := echonet_lite.InstanceList{all[0].EOJ}
	require.NoError(t, c.onInstanceList(node.IP, chunk, false))
	require.Empty(t, tracker.removed)
	require.ElementsMatch(t, []IPAndEOJ{node, all[0]}, tracker.registered)

	tracker.registered = nil
	require.NoError(t, c.onSelfNodeInstanceListS(node, true, Property{EPC: 0xd6, EDT: chunk.EDT()}))
	require.ElementsMatch(t, all[1:], tracker.removed)
	require.ElementsMatch(t, []IPAndEOJ{node, all[0]}, tracker.registered)
	d.UpdateSensors(1, 210, 40)
	frozen := d.devices.Filter(FilterCriteria{})
	d.UpdateSensors(1, 250, 45)
	old, _ := frozen.GetProperty(sensorPair(1)[1], 0xe0)
	if old.EDT[0] != 40 {
		t.Fatal("snapshot changed")
	}
	old.EDT[0] = 99
	current, _ := d.GetProperty(sensorPair(1)[1], 0xe0)
	if current.EDT[0] != 45 {
		t.Fatal("shared reading")
	}
}

func TestMeterBattery(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	d := h.data
	d.RegisterSensors([]byte{1, 2})
	const epc = echonet_lite.EPCMeterBattery
	d.UpdateMeterBattery(1, 0)
	for _, dev := range sensorPair(1) {
		require.True(t, d.IsOffline(dev))
		require.True(t, d.HasEPCInPropertyMap(dev, GetPropertyMap, epc))
		require.False(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, epc))
		p, ok := d.GetProperty(dev, epc)
		require.True(t, ok)
		require.Equal(t, []byte{0}, p.EDT)
	}
	d.UpdateSensors(1, 234, 55)
	d.UpdateMeterBattery(1, 20)
	d.UpdateMeterBattery(1, 101)
	for _, dev := range sensorPair(1) {
		p, _ := d.GetProperty(dev, epc)
		require.Equal(t, []byte{20}, p.EDT)
	}
	for _, dev := range sensorPair(2) {
		require.False(t, d.HasEPCInPropertyMap(dev, GetPropertyMap, epc))
	}
}

func TestMeterMeasurementLogging(t *testing.T) {
	pair := sensorPair(1)
	reading := ChangedProperty{EPC: echonet_lite.EPCSensorMeasurement}
	battery := ChangedProperty{EPC: echonet_lite.EPCMeterBattery}
	for _, dev := range pair {
		require.Equal(t, slog.LevelDebug, propertyUpdateLogLevel(dev, []ChangedProperty{reading}))
		require.Equal(t, slog.LevelInfo, propertyUpdateLogLevel(dev, []ChangedProperty{battery}))
		require.Equal(t, slog.LevelInfo, propertyUpdateLogLevel(dev, []ChangedProperty{reading, battery}))
	}
	require.Equal(t, slog.LevelInfo, propertyUpdateLogLevel(humidifierDevice(1), []ChangedProperty{reading}))

	// History consumes these notifications even when the logger filters DEBUG.
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	h.data.RegisterSensors([]byte{1})
	var logs syncBuffer
	var level slog.LevelVar
	level.Set(slog.LevelInfo)
	prev := slog.Default()
	defer slog.SetDefault(prev)
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: &level})))
	output := func() string {
		logs.mu.Lock()
		defer logs.mu.Unlock()
		return logs.buf.String()
	}
	h.data.UpdateSensors(1, 201, 33)
	h.data.UpdateSensors(1, 202, 34)
	for _, want := range [][]byte{{0, 201}, {33}, {0, 202}, {34}} {
		select {
		case change := <-h.PropertyChangeCh:
			require.Equal(t, echonet_lite.EPCSensorMeasurement, change.Property.EPC)
			require.Equal(t, want, []byte(change.Property.EDT))
		default:
			t.Fatal("missing measurement notification")
		}
	}
	require.NotContains(t, output(), "プロパティ更新")
	h.data.UpdateMeterBattery(1, 75)
	require.Contains(t, output(), "level=INFO msg=プロパティ更新")
	level.Set(slog.LevelDebug)
	h.data.UpdateSensors(1, 203, 35)
	require.Contains(t, output(), "level=DEBUG msg=プロパティ更新")
}
