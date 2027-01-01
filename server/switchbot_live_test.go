//go:build switchbot_live

package server

import (
	"context"
	"os"
	"testing"
	"time"

	"echonet-list/config"
	"echonet-list/echonet_lite/handler"
	"echonet-list/internal/switchbot"
	"echonet-list/protocol"
)

func TestLiveMeters(t *testing.T) {
	path := os.Getenv("SWITCHBOT_TEST_CONFIG")
	if path == "" {
		t.Skip("set SWITCHBOT_TEST_CONFIG")
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := switchbot.NewMeters(cfg.SwitchBot.Meters)
	if err != nil || len(m) == 0 {
		t.Fatal("missing or invalid meter configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	h, err := handler.NewECHONETLiteHandler(ctx, handler.ECHONETLieHandlerOptions{TestMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ws := &WebSocketServer{handler: h}
	d := h.GetDataManagementHandler()
	stop := startMeters(ctx, m, d)
	defer stop()
	seen := map[string]bool{}
	for len(seen) < 2*len(m) {
		select {
		case <-ctx.Done():
			t.Fatalf("only %d of %d sensor values", len(seen), len(m)*2)
		case change := <-h.PropertyChangeCh:
			ws.recordPropertyChange(change)
			dev := change.Device
			rows := ws.GetHistoryStore().Query(dev, handler.HistoryQuery{Limit: 1})
			value := protocol.MakePropertyData(dev.EOJ.ClassCode(), change.Property)
			if len(rows) != 1 || rows[0].Value.String != value.String || value.String == "" || rows[0].Settable || h.IsOffline(dev) {
				t.Fatal("invalid history entry")
			}
			seen[dev.EOJ.Specifier()] = true
		}
	}
	t.Logf("verified %d BLE sensor histories", len(seen))
}
