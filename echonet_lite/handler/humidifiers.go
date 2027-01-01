package handler

import (
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/internal/switchbot"
	"errors"
	"net"
	"slices"
	"sync"
	"time"
)

type HumidifierPower interface {
	Read(context.Context) (switchbot.HumidifierState, error)
	Set(context.Context, byte, byte) (switchbot.HumidifierState, error)
}

type Humidifier struct {
	Name     string
	Location []byte
	Power    HumidifierPower
}

type cloudHumidifier struct {
	Humidifier
	mu sync.Mutex
}

func humidifierDevice(n byte) IPAndEOJ {
	return IPAndEOJ{IP: net.ParseIP(sensorNodeAddress), EOJ: echonet_lite.MakeEOJ(echonet_lite.Humidifier_ClassCode, EOJInstanceCode(n))}
}

func (d *DataManagementHandler) CloudHumidifierName(dev IPAndEOJ) string {
	if !dev.IP.Equal(net.ParseIP(sensorNodeAddress)) {
		return ""
	}
	if h := d.humidifiers[dev.EOJ]; h != nil {
		return h.Name
	}
	return ""
}

// ConfigureHumidifiers runs once before starting discovery and the BLE receiver.
func (h *ECHONETLiteHandler) ConfigureHumidifiers(entries map[byte]Humidifier) {
	d := h.data
	d.humidifiers = make(map[EOJ]*cloudHumidifier, len(entries))
	for n, e := range entries {
		d.humidifiers[humidifierDevice(n).EOJ] = &cloudHumidifier{Humidifier: e}
	}
	d.RegisterSensors(nil)
	for n, e := range entries {
		dev := humidifierDevice(n)
		loc := e.Location
		if l := d.sensorLocations; l != nil {
			l.mu.Lock()
			if saved, ok := l.locations[d.GetIDString(dev)]; ok {
				loc = slices.Clone(saved)
			}
			l.mu.Unlock()
		}
		props := sensorProperties(PropertyMap{0x80: {}, 0x81: {}, 0xc1: {}}, PropertyMap{0x80: {}, 0x81: {}, 0x88: {}},
			Property{EPC: 0xc1}, Property{EPC: 0xf0}, Property{EPC: 0x81, EDT: loc}, Property{EPC: 0x82, EDT: []byte{0, 0, 'R', 4}}, Property{EPC: 0x88, EDT: []byte{0x42}})
		// Do not seed a fictitious ON value before the first confirmed status.
		props = slices.DeleteFunc(props, func(p Property) bool { return p.EPC == echonet_lite.EPCOperationStatus })
		d.devices.RegisterProperties(dev, props, time.Now())
		d.SetOffline(dev, true)
	}
}

func (d *DataManagementHandler) syncPower(parent context.Context, dev IPAndEOJ, want *Property) (DeviceAndProperties, error) {
	m := d.humidifiers[dev.EOJ]
	if m == nil || !dev.IP.Equal(net.ParseIP(sensorNodeAddress)) {
		return DeviceAndProperties{}, errors.New("unconfigured humidifier")
	}
	if !m.mu.TryLock() {
		return DeviceAndProperties{}, errors.New("humidifier busy")
	}
	defer m.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	var state switchbot.HumidifierState
	var err error
	if want == nil {
		state, err = m.Power.Read(ctx)
	} else {
		state, err = m.Power.Set(ctx, byte(want.EPC), want.EDT[0])
	}
	if err != nil && !errors.Is(err, switchbot.ErrPowerOff) && !errors.Is(err, switchbot.ErrDifferentState) {
		if parent.Err() == nil {
			d.SetOffline(dev, true)
		}
		return DeviceAndProperties{}, err
	}
	power := byte(0x31)
	if state.On {
		power = 0x30
	}
	// An empty EDT clears an old reading when the API no longer reports it.
	props := Properties{{EPC: 0x80, EDT: []byte{power}}, {EPC: 0xc1}, {EPC: 0xf0}}
	if state.Level != 0 {
		props[1].EDT = []byte{state.Level}
	}
	if state.Mode > 0 {
		props[2].EDT = []byte{state.Mode}
	}
	set := PropertyMap{0x80: {}, 0x81: {}, 0xc1: {}}
	if state.Mode != 0 {
		set.Set(0xf0)
	}
	props = append(props, Property{EPC: echonet_lite.EPCSetPropertyMap, EDT: set.Encode()})
	d.RegisterProperties(dev, props)
	d.SetOffline(dev, false)
	return DeviceAndProperties{Device: dev, Properties: props}, err
}

func (d *DataManagementHandler) PollHumidifiers(ctx context.Context) {
	var wg sync.WaitGroup
	for eoj := range d.humidifiers {
		wg.Go(func() {
			dev := humidifierDevice(byte(eoj.InstanceCode()))
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for ctx.Err() == nil {
				_, _ = d.syncPower(ctx, dev, nil)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	}
	wg.Wait()
}

func (h *CommunicationHandler) setHumidifier(dev IPAndEOJ, props Properties) (DeviceAndProperties, error) {
	d, ok := h.dataAccessor.(*DataManagementHandler)
	if !ok || d.humidifiers[dev.EOJ] == nil || len(props) != 1 || len(props[0].EDT) != 1 {
		return DeviceAndProperties{}, errors.New("invalid humidifier request")
	}
	p := props[0]
	if p.EPC == 0x81 {
		return h.setSensorLocation(dev, props)
	}
	v := p.EDT[0]
	native := p.EPC == 0xf0 && v >= 1 && v <= 7 && d.HasEPCInPropertyMap(dev, SetPropertyMap, 0xf0)
	if !(native || p.EPC == 0x80 && (v == 0x30 || v == 0x31) || p.EPC == 0xc1 && (v == 0x31 || v == 0x32 || v == 0x33 || v == 0x70)) {
		return DeviceAndProperties{}, errors.New("unsupported humidifier setting")
	}
	return d.syncPower(h.ctx, dev, &p)
}

// UpdateHumidifierBLE never changes cloud reachability, power or the set map.
// The receiver calls this serially on changed readings and on expiry (nil).
func (d *DataManagementHandler) UpdateHumidifierBLE(n byte, reading *switchbot.HumidifierReading) {
	dev := humidifierDevice(n)
	if d.humidifiers[dev.EOJ] == nil {
		return
	}
	props := Properties{{EPC: 0xc0}, {EPC: 0xc5}}
	if reading != nil {
		if reading.Target >= 0 && reading.Target <= 100 {
			props[0].EDT = []byte{byte(reading.Target)}
		}
		// Map the four discrete levels to empty, minimum, middle and maximum.
		levels := [...]byte{0x40, 0x41, 0x43, 0x45}
		if reading.Water >= 0 && reading.Water < len(levels) {
			props[1].EDT = []byte{levels[reading.Water]}
		}
	}
	get := d.GetPropertyMap(dev, GetPropertyMap)
	if get == nil {
		return
	}
	if _, known := get[0xc0]; !known {
		if reading == nil {
			return
		}
		get.Set(0xc0)
		get.Set(0xc5)
		props = append(props, Property{EPC: echonet_lite.EPCGetPropertyMap, EDT: get.Encode()})
	}
	d.RegisterProperties(dev, props)
}
