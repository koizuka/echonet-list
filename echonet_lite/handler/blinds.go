package handler

import (
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/internal/switchbot"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"
)

func blindDevice(n byte) IPAndEOJ {
	return IPAndEOJ{IP: net.ParseIP(sensorNodeAddress), EOJ: echonet_lite.MakeEOJ(echonet_lite.Blind_ClassCode, EOJInstanceCode(n))}
}

func (d *DataManagementHandler) BlindName(dev IPAndEOJ) string {
	if !dev.IP.Equal(net.ParseIP(sensorNodeAddress)) || dev.EOJ.ClassCode() != echonet_lite.Blind_ClassCode {
		return ""
	}
	n := byte(dev.EOJ.InstanceCode())
	v, _ := d.meterInfo.Load(n)
	if info, ok := v.(MeterInfo); ok && info.Name != "" {
		return info.Name
	}
	return fmt.Sprintf("SwitchBot Blind Tilt #%d", n)
}

func (d *DataManagementHandler) registerBlind(n byte, now time.Time) {
	dev := blindDevice(n)
	known := d.IsKnownDevice(dev)
	location := []byte{0}
	if l := d.sensorLocations; l != nil {
		l.mu.Lock()
		if saved, ok := l.locations[d.GetIDString(dev)]; ok {
			location = slices.Clone(saved)
		}
		l.mu.Unlock()
	}
	set := PropertyMap{0x81: {}}
	extra := Properties{
		{EPC: 0x81, EDT: location}, {EPC: 0x82, EDT: []byte{0, 0, 'R', 3}}, {EPC: 0x88, EDT: []byte{0x42}},
		{EPC: 0xf0}, {EPC: 0xf1}, {EPC: 0xf2}, {EPC: 0xf3}, {EPC: 0xf4}}
	if d.blindControls[n] != nil {
		set.Set(0xf5)
		extra = append(extra, Property{EPC: 0xf5})
	}
	props := sensorProperties(set, PropertyMap{0x80: {}, 0x81: {}, 0x88: {}}, extra...)
	if known {
		// Refresh permissions without changing location, readings or availability.
		for _, p := range props {
			if p.EPC == 0x9e || p.EPC == 0x9f {
				d.devices.RegisterProperties(dev, Properties{p}, now)
			}
		}
		return
	}
	d.devices.RegisterProperties(dev, props, now)
	d.SetOffline(dev, true)
}

func (d *DataManagementHandler) UpdateBlind(n byte, v switchbot.BlindReading) {
	dev := blindDevice(n)
	direction := byte(4)
	var opening []byte
	if v.Calibrated {
		switch {
		case v.Position < 50:
			direction = 1
		case v.Position == 50:
			direction = 2
		default:
			direction = 3
		}
		opening = []byte{2 * min(v.Position, 100-v.Position)}
	}
	moving := byte(0)
	if v.Moving {
		moving = 1
	}
	d.SetOffline(dev, false)
	props := Properties{{EPC: 0xf0, EDT: []byte{direction}}, {EPC: 0xf1, EDT: opening}, {EPC: 0xf2, EDT: []byte{v.Battery}}, {EPC: 0xf3, EDT: []byte{v.Light}}, {EPC: 0xf4, EDT: []byte{moving}}}
	if b := d.blindControls[n]; b != nil {
		p := Property{EPC: 0xf5}
		if v.Calibrated {
			p.EDT = []byte{v.Position}
		}
		props = append(props, p)
		b.mu.Lock()
		b.last = v
		b.at = time.Now()
		if b.changed != nil {
			close(b.changed)
		}
		b.changed = make(chan struct{})
		b.mu.Unlock()
	}
	d.RegisterProperties(dev, props)
}

func (d *DataManagementHandler) ExpireBlind(n byte) { d.SetOffline(blindDevice(n), true) }

type blindControl struct {
	send    func(context.Context, byte) error
	busy    sync.Mutex
	mu      sync.Mutex
	last    switchbot.BlindReading
	at      time.Time
	changed chan struct{}
}

// ConfigureBlind runs before catalog registration and BLE discovery.
func (d *DataManagementHandler) ConfigureBlind(n byte, send func(context.Context, byte) error) {
	if d.blindControls == nil {
		d.blindControls = map[byte]*blindControl{}
	}
	d.blindControls[n] = &blindControl{send: send}
}

func (b *blindControl) snapshot() (switchbot.BlindReading, time.Time, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last, b.at, b.changed
}

// Blind Tilt sometimes stops one BLE step (two opening percentage points)
// from an intermediate target. Never infer movement from the starting position,
// or report full closure, full opening or a change of side approximately.
func blindReached(start, target, actual byte) bool {
	if actual == target {
		return true
	}
	if target == 0 || target == 50 || target == 100 || actual == 0 || actual == 50 || actual == 100 || (actual < 50) != (target < 50) {
		return false
	}
	movedToward := start < target && actual > start || start > target && actual < start
	return movedToward && (actual == target-1 || actual == target+1)
}

func (h *CommunicationHandler) setBlind(dev IPAndEOJ, p Property) (DeviceAndProperties, error) {
	d, ok := h.dataAccessor.(*DataManagementHandler)
	if !ok || len(p.EDT) != 1 || p.EDT[0] > 100 || !d.HasEPCInPropertyMap(dev, SetPropertyMap, 0xf5) {
		return DeviceAndProperties{}, errors.New("invalid blind request")
	}
	b := d.blindControls[byte(dev.EOJ.InstanceCode())]
	if b == nil || !b.busy.TryLock() {
		return DeviceAndProperties{}, errors.New("blind unavailable or busy")
	}
	defer b.busy.Unlock()
	v, at, _ := b.snapshot()
	if d.IsOffline(dev) || time.Since(at) > 15*time.Second || !v.Calibrated || v.Moving {
		return DeviceAndProperties{}, errors.New("blind requires a recent stationary calibrated reading")
	}
	target := p.EDT[0]
	result := DeviceAndProperties{Device: dev, Properties: Properties{p}}
	if v.Position == target {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(h.ctx, 25*time.Second)
	defer cancel()
	post, stop := context.WithTimeout(ctx, 5*time.Second)
	// A timed out POST may still move the blind. Never retry it.
	err := b.send(post, target)
	stop()
	for {
		current, seen, changed := b.snapshot()
		if seen.After(at) && current.Calibrated && !current.Moving && blindReached(v.Position, target, current.Position) {
			result.Properties[0].EDT = []byte{current.Position}
			return result, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			if err != nil {
				return DeviceAndProperties{}, err
			}
			return DeviceAndProperties{}, switchbot.ErrDifferentState
		}
	}
}
