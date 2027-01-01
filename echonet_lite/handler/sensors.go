package handler

import (
	"bytes"
	"echonet-list/echonet_lite"
	"encoding/binary"
	"fmt"
	"maps"
	"net"
	"slices"
	"time"
)

// This loopback address is a cache/history key only. No socket is opened.
const sensorNodeAddress = "127.0.0.110"

func sensorIdentity() Property {
	id := echonet_lite.IdentificationNumber{ManufacturerCode: echonet_lite.ManufacturerCodeEDTs["Experimental"], UniqueIdentifier: []byte("SwitchBot-BLE")}
	return *id.Property()
}

func isSensorNode(data DataAccessor, ip net.IP) bool {
	if !ip.Equal(net.ParseIP(sensorNodeAddress)) {
		return false
	}
	id, ok := data.GetProperty(IPAndEOJ{IP: ip, EOJ: echonet_lite.NodeProfileObject}, echonet_lite.EPC_NPO_IDNumber)
	return ok && bytes.Equal(id.EDT, sensorIdentity().EDT)
}

func sensorPair(instance byte) [2]IPAndEOJ {
	ip := net.ParseIP(sensorNodeAddress)
	n := EOJInstanceCode(instance)
	return [2]IPAndEOJ{
		{IP: ip, EOJ: echonet_lite.MakeEOJ(echonet_lite.TemperatureSensor_ClassCode, n)},
		{IP: ip, EOJ: echonet_lite.MakeEOJ(echonet_lite.HumiditySensor_ClassCode, n)},
	}
}

func sensorProperties(set, announce PropertyMap, extra ...Property) Properties {
	get := PropertyMap{0x8a: {}, 0x80: {}, 0x9d: {}, 0x9e: {}, 0x9f: {}}
	var present Properties
	for _, p := range extra {
		get.Set(p.EPC)
		if len(p.EDT) > 0 {
			present = append(present, p)
		}
	}
	return append(Properties{
		{EPC: echonet_lite.EPCOperationStatus, EDT: []byte{0x30}},
		{EPC: echonet_lite.EPCStatusAnnouncementPropertyMap, EDT: announce.Encode()},
		{EPC: echonet_lite.EPCManufacturerCode, EDT: echonet_lite.ManufacturerCodeEDTs["Experimental"]},
		{EPC: echonet_lite.EPCSetPropertyMap, EDT: set.Encode()},
		{EPC: echonet_lite.EPCGetPropertyMap, EDT: get.Encode()},
	}, present...)
}

// RegisterSensors rebuilds local metadata without running network discovery
// hooks or recording constant metadata as measurement changes.
func (d *DataManagementHandler) RegisterSensors(instances []byte) {
	d.RegisterCatalog(instances, nil)
}

func (d *DataManagementHandler) RegisterCatalog(instances, blinds []byte) {
	ip := net.ParseIP(sensorNodeAddress)
	node := IPAndEOJ{IP: ip, EOJ: echonet_lite.NodeProfileObject}

	var list echonet_lite.InstanceList
	slices.Sort(instances)
	for _, n := range instances {
		for _, dev := range sensorPair(n) {
			list = append(list, dev.EOJ)
		}
	}
	for _, eoj := range slices.Sorted(maps.Keys(d.humidifiers)) {
		list = append(list, eoj)
	}
	slices.Sort(blinds)
	for _, n := range blinds {
		list = append(list, blindDevice(n).EOJ)
	}
	// D6 reports the total count but carries at most 84 EOJs. D5 is announcement-only.
	short := list[:min(len(list), 84)]
	edt := short.EDT()
	edt[0] = byte(min(len(list), 255))
	// Part 2 §6 (5), (8): D4 includes the node profile, D7 excludes it.
	classes := []byte{2, 0, 0x11, 0, 0x12}
	if len(instances) == 0 {
		classes = []byte{0}
	}
	if len(blinds) > 0 {
		classes[0]++
		classes = append(classes, 2, 0x60)
	}
	if len(d.humidifiers) > 0 {
		classes[0]++
		classes = append(classes, 1, 0x39)
	}
	props := sensorProperties(nil, PropertyMap{0x80: {}, 0xd5: {}}, sensorIdentity(),
		Property{EPC: echonet_lite.EPC_NPO_VersionInfo, EDT: append(echonet_lite.ECHONETLite_Version.EDT(), 0)},
		Property{EPC: echonet_lite.EPC_NPO_SelfNodeInstances, EDT: []byte{0, byte(len(list) >> 8), byte(len(list))}},
		Property{EPC: echonet_lite.EPC_NPO_SelfNodeClasses, EDT: []byte{0, classes[0] + 1}},
		Property{EPC: echonet_lite.EPC_NPO_SelfNodeClassListS, EDT: classes},
		Property{EPC: echonet_lite.EPC_NPO_SelfNodeInstanceListS, EDT: edt})
	now := time.Now()
	d.devices.RegisterProperties(node, props, now)
	for _, n := range blinds {
		d.registerBlind(n, now)
	}
	for _, n := range instances {
		pair := sensorPair(n)
		location := []byte{0}
		if l := d.sensorLocations; l != nil {
			l.mu.Lock()
			if saved, ok := l.locations[d.GetIDString(pair[0])]; ok {
				location = slices.Clone(saved)
			}
			l.mu.Unlock()
		}
		for _, dev := range pair {
			if d.IsKnownDevice(dev) {
				continue
			}
			props := sensorProperties(PropertyMap{0x81: {}}, PropertyMap{0x80: {}, 0x81: {}, 0x88: {}},
				Property{EPC: echonet_lite.EPCStandardVersion, EDT: []byte{0, 0, 'R', 3}},
				Property{EPC: echonet_lite.EPCFaultStatus, EDT: []byte{0x42}},
				Property{EPC: echonet_lite.EPCSensorMeasurement},
				Property{EPC: echonet_lite.EPCInstallationLocation, EDT: location})
			d.devices.RegisterProperties(dev, props, now)
			d.SetOffline(dev, true)
		}
	}
}

func (d *DataManagementHandler) UpdateSensors(instance byte, tenths int16, humidity byte) {
	values := [2][]byte{binary.BigEndian.AppendUint16(nil, uint16(tenths)), {humidity}}
	for i, dev := range sensorPair(instance) {
		d.SetOffline(dev, false)
		d.RegisterProperties(dev, Properties{{EPC: echonet_lite.EPCSensorMeasurement, EDT: values[i]}})
	}
}

// UpdateMeterBattery mirrors the physical battery on both read-only sensor
// objects. A battery packet alone must not refresh temperature or availability.
func (d *DataManagementHandler) UpdateMeterBattery(n, level byte) {
	if level > 100 {
		return
	}
	const epc = echonet_lite.EPCMeterBattery
	for _, dev := range sensorPair(n) {
		if old, ok := d.GetProperty(dev, epc); ok && len(old.EDT) == 1 && old.EDT[0] == level {
			continue
		}
		get := d.GetPropertyMap(dev, GetPropertyMap)
		if get == nil {
			continue
		}
		props := Properties{{EPC: epc, EDT: []byte{level}}}
		if _, known := get[epc]; !known {
			get.Set(epc)
			props = append(props, Property{EPC: echonet_lite.EPCGetPropertyMap, EDT: get.Encode()})
		}
		d.RegisterProperties(dev, props)
	}
}

func (d *DataManagementHandler) ExpireSensors(instance byte) {
	for _, dev := range sensorPair(instance) {
		d.SetOffline(dev, true)
	}
}

type MeterInfo struct {
	Name string
	Hub2 bool
}

func (d *DataManagementHandler) IsHub2(dev IPAndEOJ) bool {
	if d.MeterName(dev) == "" {
		return false
	}
	v, _ := d.meterInfo.Load(byte(dev.EOJ.InstanceCode()))
	info, _ := v.(MeterInfo)
	return info.Hub2
}

func (d *DataManagementHandler) MeterName(dev IPAndEOJ) string {
	if !dev.IP.Equal(net.ParseIP(sensorNodeAddress)) {
		return ""
	}
	n := byte(dev.EOJ.InstanceCode())
	pair := sensorPair(n)
	if dev.EOJ != pair[0].EOJ && dev.EOJ != pair[1].EOJ {
		return ""
	}
	v, _ := d.meterInfo.Load(n)
	info, _ := v.(MeterInfo)
	if info.Name == "" {
		return fmt.Sprintf("SwitchBot #%d", n)
	}
	return info.Name
}

// SensorUpdates coalesces catalog changes independently of the device event queue.
func (d *DataManagementHandler) SensorUpdates() <-chan struct{} { return d.sensorUpdates }

func (d *DataManagementHandler) SetMeterInfo(names map[byte]MeterInfo) {
	changed := false
	for n, name := range names {
		if old, _ := d.meterInfo.Swap(n, name); old != name {
			changed = true
		}
	}
	if changed {
		select {
		case d.sensorUpdates <- struct{}{}:
		default:
		}
	}
}

func (h *CommunicationHandler) setSensorLocation(dev IPAndEOJ, props Properties) (DeviceAndProperties, error) {
	l := h.deviceLocations
	if l == nil || len(props) != 1 || props[0].EPC != echonet_lite.EPCInstallationLocation || !h.dataAccessor.HasEPCInPropertyMap(dev, SetPropertyMap, props[0].EPC) {
		return DeviceAndProperties{}, fmt.Errorf("only sensor location is writable")
	}
	edt := props[0].EDT
	if len(edt) != 1 || (edt[0] > 0 && edt[0] < 8) || (edt[0] >= 128 && edt[0] != 255) {
		return DeviceAndProperties{}, fmt.Errorf("invalid installation location")
	}
	sensors := sensorPair(byte(dev.EOJ.InstanceCode()))
	pair := sensors[:]
	if dev.EOJ.ClassCode() == echonet_lite.Humidifier_ClassCode || dev.EOJ.ClassCode() == echonet_lite.Blind_ClassCode {
		pair = []IPAndEOJ{dev}
	}
	defer l.lockDevice(pair[0])()
	id := h.dataAccessor.GetIDString(pair[0])
	if id == "" {
		return DeviceAndProperties{}, fmt.Errorf("unknown sensor")
	}
	if err := l.storeSensorLocation(id, edt); err != nil {
		return DeviceAndProperties{}, err
	}
	for _, target := range pair {
		h.dataAccessor.RegisterProperties(target, props)
	}
	return DeviceAndProperties{Device: dev, Properties: props}, nil
}

// Local sensors have no physical device to recover the location from.
func (l *DeviceLocations) storeSensorLocation(id IDString, edt []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	old, ok := l.locations[id]
	l.locations[id] = slices.Clone(edt)
	if err := l.writeFile(); err != nil {
		if ok {
			l.locations[id] = old
		} else {
			delete(l.locations, id)
		}
		return err
	}
	return nil
}
