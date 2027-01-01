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

// HumidifierReading contains only the fields sourced from BLE. Negative values
// mean no applicable target or no tank, distinct from zero and empty.
type HumidifierReading struct {
	On     bool
	Mode   byte
	Target int
	Water  int
}

func humidifierReading(m []byte) *HumidifierReading {
	if len(m) < 17 {
		return nil
	}
	v := &HumidifierReading{On: m[7]&128 != 0, Mode: m[7] & 15, Target: -1, Water: int(m[11] & 3)}
	if m[8]&4 != 0 {
		v.Water = -1
	}
	target := int(m[16] & 127)
	if (v.Mode == 5 || v.Mode == 6) && target <= 100 {
		v.Target = target
	}
	return v
}

type Sample struct {
	Instance byte
	Reading
	Humidifier *HumidifierReading
}

// Receiver swaps immutable address maps without interrupting discovery.
type Receiver struct {
	meters atomic.Pointer[Meters]
	// Immutable after startup, separate from the dynamically refreshed meters.
	Humidifiers Meters
}

func (r *Receiver) Configure(m Meters) { r.meters.Store(&m) }

// Watch keeps the controller running across BlueZ restarts. Only the device
// type is retained between signals, never measurement bytes from a past event.
func (r *Receiver) Watch(ctx context.Context, out chan<- Sample) {
	for ctx.Err() == nil {
		models := map[byte]string{}
		humidifierModels := map[byte]bool{}
		err := discover(ctx, func() {}, 0, func(ev *dbus.Signal) {
			path, p := deviceUpdate(ev)
			if n, configured := r.Humidifiers[path]; configured {
				s, m := advertisement(p)
				if len(s) > 0 {
					id := s[0] & 127
					humidifierModels[n] = id == 0x23 || id == 0x03
				}
				if humidifierModels[n] {
					if v := humidifierReading(m); v != nil {
						select {
						case out <- Sample{Instance: n, Humidifier: v}:
						case <-ctx.Done():
						}
					}
				}
				return
			}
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
				case out <- Sample{Instance: n, Reading: value}:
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
