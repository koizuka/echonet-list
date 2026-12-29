package server

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/handler"
	"echonet-list/protocol"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// deviceIDTestClient は handler.Devices を実データとして返すクライアント
type deviceIDTestClient struct {
	mockECHONETListClient
	devices handler.Devices
	target  handler.DeviceAndProperties
}

func (c *deviceIDTestClient) GetIDString(device echonet_lite.IPAndEOJ) handler.IDString {
	return c.devices.GetIDString(device)
}

func (c *deviceIDTestClient) ListDevices(_ handler.FilterCriteria) []handler.DeviceAndProperties {
	return []handler.DeviceAndProperties{c.target}
}

func (c *deviceIDTestClient) GetProperties(_ echonet_lite.IPAndEOJ, _ []echonet_lite.EPCType, _ bool) (handler.DeviceAndProperties, error) {
	return c.target, nil
}

func (c *deviceIDTestClient) SetProperties(_ echonet_lite.IPAndEOJ, _ echonet_lite.Properties) (handler.DeviceAndProperties, error) {
	return c.target, nil
}

// captureTransport は送信されたメッセージをチャネルに流す
type captureTransport struct {
	mockHeartbeatTransport
	messages chan []byte
}

func (t *captureTransport) SendMessage(_ string, message []byte) error {
	t.messages <- message
	return nil
}

func (t *captureTransport) BroadcastMessage(message []byte) error {
	t.messages <- message
	return nil
}

// TestDeviceIDMatchesGetIDString は、Device を送るすべての経路で id が
// NodeProfileObject 由来の GetIDString() と一致することを確認する
func TestDeviceIDMatchesGetIDString(t *testing.T) {
	const wantID = "029101:00000B:00000EF0010203040506070809"

	npoID := echonet_lite.Property{EPC: echonet_lite.EPC_NPO_IDNumber, EDT: []byte{
		0xFE, 0x00, 0x00, 0x0B, 0x00, 0x00, 0x0E, 0xF0, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09}}
	ownID := echonet_lite.Property{EPC: echonet_lite.EPCIdentificationNumber, EDT: []byte{
		0xFE, 0x00, 0x00, 0x0B, 0x00, 0x00, 0x02, 0x91, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0xAA}}
	power := echonet_lite.Property{EPC: 0x80, EDT: []byte{0x30}}

	ip := net.ParseIP("192.168.1.10")
	light := echonet_lite.IPAndEOJ{IP: ip, EOJ: echonet_lite.MakeEOJ(0x0291, 1)}
	npo := echonet_lite.IPAndEOJ{IP: ip, EOJ: echonet_lite.NodeProfileObject}

	scenarios := []struct {
		name       string
		npoProps   echonet_lite.Properties
		lightProps echonet_lite.Properties
		want       string
	}{
		{"NodeProfileObject と機器自身の 0x83 が異なる", echonet_lite.Properties{npoID}, echonet_lite.Properties{power, ownID}, wantID},
		{"機器自身が 0x83 を持たない", echonet_lite.Properties{npoID}, echonet_lite.Properties{power}, wantID},
		{"NodeProfileObject の 0x83 が未取得", nil, echonet_lite.Properties{power, ownID}, ""},
	}

	mustMessage := func(t *testing.T, msgType protocol.MessageType, payload any) *protocol.Message {
		t.Helper()
		raw, err := json.Marshal(payload)
		require.NoError(t, err)
		return &protocol.Message{Type: msgType, Payload: raw, RequestID: "req"}
	}
	resultID := func(t *testing.T, result protocol.CommandResultPayload) string {
		t.Helper()
		require.True(t, result.Success, "error: %+v", result.Error)
		var device protocol.Device
		require.NoError(t, json.Unmarshal(result.Data, &device))
		return string(device.ID)
	}
	receive := func(t *testing.T, transport *captureTransport, payload any) {
		t.Helper()
		select {
		case data := <-transport.messages:
			var msg protocol.Message
			require.NoError(t, json.Unmarshal(data, &msg))
			require.NoError(t, json.Unmarshal(msg.Payload, payload))
		case <-time.After(5 * time.Second):
			t.Fatal("メッセージが送信されない")
		}
	}

	paths := []struct {
		name string
		id   func(t *testing.T, ws *WebSocketServer, transport *captureTransport) string
	}{
		{"initial_state", func(t *testing.T, ws *WebSocketServer, transport *captureTransport) string {
			require.NoError(t, ws.generateAndSendInitialState("conn"))
			var payload protocol.InitialStatePayload
			receive(t, transport, &payload)
			require.Contains(t, payload.Devices, light.Specifier())
			return string(payload.Devices[light.Specifier()].ID)
		}},
		{"list_devices", func(t *testing.T, ws *WebSocketServer, _ *captureTransport) string {
			return resultID(t, ws.handleListDevicesFromClient(mustMessage(t, protocol.MessageTypeListDevices,
				protocol.ListDevicesPayload{Targets: []string{light.Specifier()}})))
		}},
		{"get_properties", func(t *testing.T, ws *WebSocketServer, _ *captureTransport) string {
			return resultID(t, ws.handleGetPropertiesFromClient(mustMessage(t, protocol.MessageTypeGetProperties,
				protocol.GetPropertiesPayload{Targets: []string{light.Specifier()}, EPCs: []string{"80"}})))
		}},
		{"set_properties", func(t *testing.T, ws *WebSocketServer, _ *captureTransport) string {
			return resultID(t, ws.handleSetPropertiesFromClient(mustMessage(t, protocol.MessageTypeSetProperties,
				protocol.SetPropertiesPayload{Target: light.Specifier(), Properties: protocol.PropertyMap{"80": {EDT: "MA=="}}})))
		}},
		{"device_added", func(t *testing.T, ws *WebSocketServer, transport *captureTransport) string {
			notifications := make(chan handler.DeviceNotification, 1)
			ws.notificationCh = notifications
			go ws.listenForNotifications()
			notifications <- handler.DeviceNotification{Device: light, Type: handler.DeviceAdded}
			var payload protocol.DeviceAddedPayload
			receive(t, transport, &payload)
			return string(payload.Device.ID)
		}},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, path := range paths {
				t.Run(path.name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					liteHandler, err := handler.NewECHONETLiteHandler(ctx, handler.ECHONETLieHandlerOptions{TestMode: true})
					require.NoError(t, err)
					defer func() { _ = liteHandler.Close() }()

					devices := handler.NewDevices()
					devices.RegisterProperties(light, sc.lightProps, time.Now())
					devices.RegisterProperties(npo, sc.npoProps, time.Now())
					require.Equal(t, sc.want, string(devices.GetIDString(light)))

					transport := &captureTransport{messages: make(chan []byte, 10)}
					ws := &WebSocketServer{
						ctx:       ctx,
						transport: transport,
						handler:   liteHandler,
						echonetClient: &deviceIDTestClient{
							devices: devices,
							target:  handler.DeviceAndProperties{Device: light, Properties: sc.lightProps},
						},
					}
					assert.Equal(t, sc.want, path.id(t, ws, transport))
				})
			}
		})
	}
}
