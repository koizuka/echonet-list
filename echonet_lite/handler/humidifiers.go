package handler

import (
	"context"
	"echonet-list/echonet_lite"
	"errors"
	"net"
	"slices"
	"sync"
	"time"
)

type HumidifierPower interface {
	Read(context.Context) (bool, error)
	Set(context.Context, bool) error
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
		props := sensorProperties(PropertyMap{0x80: {}, 0x81: {}}, PropertyMap{0x80: {}, 0x81: {}, 0x88: {}},
			Property{EPC: 0x81, EDT: loc}, Property{EPC: 0x82, EDT: []byte{0, 0, 'R', 4}}, Property{EPC: 0x88, EDT: []byte{0x42}})
		// Do not seed a fictitious ON value before the first confirmed status.
		props = slices.DeleteFunc(props, func(p Property) bool { return p.EPC == echonet_lite.EPCOperationStatus })
		d.devices.RegisterProperties(dev, props, time.Now())
		d.SetOffline(dev, true)
	}
}

func (d *DataManagementHandler) syncPower(parent context.Context, dev IPAndEOJ, want *bool) (DeviceAndProperties, error) {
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
	var on bool
	var err error
	if want == nil {
		on, err = m.Power.Read(ctx)
	} else {
		on = *want
		err = m.Power.Set(ctx, on)
	}
	if err != nil {
		if parent.Err() == nil {
			d.SetOffline(dev, true)
		}
		return DeviceAndProperties{}, err
	}
	value := byte(0x31)
	if on {
		value = 0x30
	}
	props := Properties{{EPC: 0x80, EDT: []byte{value}}}
	d.RegisterProperties(dev, props)
	d.SetOffline(dev, false)
	return DeviceAndProperties{Device: dev, Properties: props}, nil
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
	if p.EPC != 0x80 || (p.EDT[0] != 0x30 && p.EDT[0] != 0x31) {
		return DeviceAndProperties{}, errors.New("invalid humidifier power")
	}
	on := p.EDT[0] == 0x30
	return d.syncPower(h.ctx, dev, &on)
}
