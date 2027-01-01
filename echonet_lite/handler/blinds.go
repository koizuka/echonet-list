package handler

import (
	"echonet-list/echonet_lite"
	"echonet-list/internal/switchbot"
	"fmt"
	"net"
	"slices"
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
	if d.IsKnownDevice(dev) {
		return
	}
	location := []byte{0}
	if l := d.sensorLocations; l != nil {
		l.mu.Lock()
		if saved, ok := l.locations[d.GetIDString(dev)]; ok {
			location = slices.Clone(saved)
		}
		l.mu.Unlock()
	}
	props := sensorProperties(PropertyMap{0x81: {}}, PropertyMap{0x80: {}, 0x81: {}, 0x88: {}},
		Property{EPC: 0x81, EDT: location}, Property{EPC: 0x82, EDT: []byte{0, 0, 'R', 3}}, Property{EPC: 0x88, EDT: []byte{0x42}},
		Property{EPC: 0xf0}, Property{EPC: 0xf1}, Property{EPC: 0xf2}, Property{EPC: 0xf3}, Property{EPC: 0xf4})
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
	d.RegisterProperties(dev, Properties{{EPC: 0xf0, EDT: []byte{direction}}, {EPC: 0xf1, EDT: opening}, {EPC: 0xf2, EDT: []byte{v.Battery}}, {EPC: 0xf3, EDT: []byte{v.Light}}, {EPC: 0xf4, EDT: []byte{moving}}})
}

func (d *DataManagementHandler) ExpireBlind(n byte) { d.SetOffline(blindDevice(n), true) }
