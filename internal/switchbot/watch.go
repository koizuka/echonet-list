package switchbot

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

// Meters maps configured BlueZ object paths to stable ECHONET instance numbers.
type Meters map[dbus.ObjectPath]byte

func NewMeters(entries map[string]int) (Meters, error) {
	meters := Meters{}
	used := map[int]bool{}
	for address, n := range entries {
		id := strings.ToUpper(strings.ReplaceAll(address, ":", ""))
		raw, err := hex.DecodeString(id)
		if err != nil || len(raw) != 6 {
			return nil, fmt.Errorf("invalid SwitchBot address for instance %d", n)
		}
		path := dbus.ObjectPath(adapter + "/dev_" + strings.ReplaceAll(fmt.Sprintf("% X", raw), " ", "_"))
		if n < 1 || n > 127 || used[n] || meters[path] != 0 {
			return nil, fmt.Errorf("SwitchBot addresses and instances (1..127) must be unique")
		}
		used[n] = true
		meters[path] = byte(n)
	}
	return meters, nil
}

type Sample struct {
	Instance byte
	Reading
}

// Receiver swaps immutable address maps without interrupting discovery.
type Receiver struct{ meters atomic.Pointer[Meters] }

func (r *Receiver) Configure(m Meters) { r.meters.Store(&m) }

// Watch keeps the controller running across BlueZ restarts. Only the device
// type is retained between signals, never measurement bytes from a past event.
func (r *Receiver) Watch(ctx context.Context, out chan<- Sample) {
	for ctx.Err() == nil {
		models := map[byte]string{}
		err := discover(ctx, func() {}, 0, func(ev *dbus.Signal) {
			path, p := deviceUpdate(ev)
			n, ok := (*r.meters.Load())[path]
			if !ok {
				return
			}
			s, manufacturer := advertisement(p)
			if len(s) > 0 {
				models[n] = meterModel(s)
			}
			if value, ok := measurement(models[n], s, manufacturer); ok {
				select {
				case out <- Sample{n, value}:
				case <-ctx.Done():
				}
			}
		})
		if ctx.Err() != nil {
			return
		}
		slog.Warn("SwitchBot discovery interrupted; retrying", "err", err)
		select {
		case <-time.After(15 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}
