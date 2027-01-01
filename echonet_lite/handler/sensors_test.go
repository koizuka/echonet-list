package handler

import (
	"echonet-list/echonet_lite"
	"net"
	"path/filepath"
	"testing"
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
