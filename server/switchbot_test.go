package server

import (
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/handler"
	"echonet-list/protocol"
	"encoding/json"
	"testing"
	"time"
)

func TestMeterHistory(t *testing.T) {
	h, err := handler.NewECHONETLiteHandler(context.Background(), handler.ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ws := &WebSocketServer{handler: h, deviceResolver: h.GetDataManagementHandler().IsKnownDevice}
	d := h.GetDataManagementHandler()
	d.RegisterSensors([]byte{2, 1})
	d.UpdateSensors(1, -34, 45)
	d.UpdateSensors(1, -34, 45)
	d.UpdateSensors(1, -33, 45)
	d.UpdateSensors(2, 230, 55)
	if len(h.PropertyChangeCh) != 5 {
		t.Fatalf("unexpected change count %d", len(h.PropertyChangeCh))
	}
	for len(h.PropertyChangeCh) > 0 {
		ws.recordPropertyChange(<-h.PropertyChangeCh)
	}
	now := time.Now()
	expireMeters(d, map[byte]time.Time{1: now.Add(-meterTimeout), 2: now}, now)
	count := 0
	for _, entry := range d.ListDevices(handler.FilterCriteria{}) {
		dev := entry.Device
		if dev.EOJ == echonet_lite.NodeProfileObject {
			continue
		}
		count++
		if h.GetIDString(dev) == "" {
			t.Fatal("missing stable ID")
		}
		if !d.HasEPCInPropertyMap(dev, handler.GetPropertyMap, 0xe0) || d.HasEPCInPropertyMap(dev, handler.SetPropertyMap, 0xe0) {
			t.Fatal("invalid property map")
		}
		wire := protocol.DeviceToProtocol(dev, h.GetIDString(dev), entry.Properties, h.GetLastUpdateTime(dev), h.IsOffline(dev))
		want := map[string]string{"0011:1": "-3.3℃", "0012:1": "45%", "0011:2": "23.0℃", "0012:2": "55%"}
		if wire.Properties["E0"].String != want[wire.EOJ] || wire.IsOffline != (wire.EOJ == "0011:1" || wire.EOJ == "0012:1") {
			t.Fatalf("unexpected device %+v", wire)
		}
		all := false
		payload, err := json.Marshal(protocol.GetDeviceHistoryPayload{Target: dev.Specifier(), SettableOnly: &all})
		if err != nil {
			t.Fatal(err)
		}
		result := ws.handleGetDeviceHistoryFromClient(&protocol.Message{Type: protocol.MessageTypeGetDeviceHistory, Payload: payload})
		if !result.Success {
			t.Fatal(result.Error)
		}
		var response protocol.DeviceHistoryResponse
		if err := json.Unmarshal(result.Data, &response); err != nil {
			t.Fatal(err)
		}
		rows := response.Entries
		expected := 1
		if wire.EOJ == "0011:1" {
			expected = 2
		}
		if len(rows) != expected || rows[0].Settable || rows[0].Value.String != want[wire.EOJ] {
			t.Fatalf("history %+v", rows)
		}
	}
	if count != 4 {
		t.Fatalf("sensor count %d", count)
	}
	d.UpdateSensors(1, -33, 45)
	for _, entry := range d.ListDevices(handler.FilterCriteria{}) {
		if h.IsOffline(entry.Device) {
			t.Fatal("failed to recover")
		}
	}
}
