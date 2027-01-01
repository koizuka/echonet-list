package handler

import (
	"bytes"
	"echonet-list/echonet_lite"
	"encoding/binary"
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

func readOnlyProperties(extra ...Property) Properties {
	get := PropertyMap{0x80: {}, 0x9d: {}, 0x9e: {}, 0x9f: {}}
	var present Properties
	for _, p := range extra {
		get.Set(p.EPC)
		if len(p.EDT) > 0 {
			present = append(present, p)
		}
	}
	return append(Properties{
		{EPC: echonet_lite.EPCOperationStatus, EDT: []byte{0x30}},
		{EPC: echonet_lite.EPCStatusAnnouncementPropertyMap, EDT: []byte{0}},
		{EPC: echonet_lite.EPCSetPropertyMap, EDT: []byte{0}},
		{EPC: echonet_lite.EPCGetPropertyMap, EDT: get.Encode()},
	}, present...)
}

// RegisterSensors rebuilds local metadata without running network discovery
// hooks or recording constant metadata as measurement changes.
func (d *DataManagementHandler) RegisterSensors(instances []byte) {
	ip := net.ParseIP(sensorNodeAddress)
	node := IPAndEOJ{IP: ip, EOJ: echonet_lite.NodeProfileObject}

	var list echonet_lite.InstanceList
	slices.Sort(instances)
	for _, n := range instances {
		for _, dev := range sensorPair(n) {
			list = append(list, dev.EOJ)
		}
	}
	props := readOnlyProperties(sensorIdentity(), Property{EPC: echonet_lite.EPC_NPO_SelfNodeInstanceListS, EDT: list.EDT()})
	now := time.Now()
	d.devices.RegisterProperties(node, props, now)
	for _, n := range instances {
		for _, dev := range sensorPair(n) {
			props := readOnlyProperties(Property{EPC: echonet_lite.EPCSensorMeasurement})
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

func (d *DataManagementHandler) ExpireSensors(instance byte) {
	for _, dev := range sensorPair(instance) {
		d.SetOffline(dev, true)
	}
}
