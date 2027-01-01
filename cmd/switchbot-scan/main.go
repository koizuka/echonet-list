// Command switchbot-scan samples nearby SwitchBot advertisements via BlueZ.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	adapter    = "/org/bluez/hci0"
	device     = "org.bluez.Device1"
	manager    = "org.freedesktop.DBus.ObjectManager"
	properties = "org.freedesktop.DBus.Properties"
)

type props = map[string]dbus.Variant

func main() {
	duration := flag.Duration("duration", 30*time.Second, "scan time")
	addresses := flag.Bool("addresses", false, "include Bluetooth addresses in output")
	meter := flag.String("meter", "", "confirmed meter address for manufacturer-only advertisements")
	flag.Parse()
	var confirmed dbus.ObjectPath
	if *meter != "" {
		addr, err := net.ParseMAC(*meter)
		if err != nil || len(addr) != 6 {
			fmt.Fprintln(os.Stderr, "expected a six-byte meter address")
			os.Exit(2)
		}
		confirmed = dbus.ObjectPath(adapter + "/dev_" + strings.ToUpper(strings.ReplaceAll(addr.String(), ":", "_")))
	}
	if *duration <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := scan(*duration, *addresses, confirmed); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func scan(duration time.Duration, addresses bool, confirmed dbus.ObjectPath) error {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer c.Close()
	events := make(chan *dbus.Signal, 256)
	c.Signal(events)
	for _, iface := range []string{manager, properties} {
		if err := c.AddMatchSignal(dbus.WithMatchSender("org.bluez"), dbus.WithMatchInterface(iface)); err != nil {
			return err
		}
	}
	a := c.Object("org.bluez", adapter)
	filter := props{"Transport": dbus.MakeVariant("le"), "DuplicateData": dbus.MakeVariant(true)}
	if err := a.Call("org.bluez.Adapter1.SetDiscoveryFilter", 0, filter).Err; err != nil {
		return err
	}
	discovery := a.Call("org.bluez.Adapter1.StartDiscovery", 0)
	if err := discovery.Err; err != nil {
		return fmt.Errorf("start discovery (check bluetoothctl show): %w", err)
	}
	defer a.Call("org.bluez.Adapter1.StopDiscovery", 0)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	start := time.Now()
	stats := map[dbus.ObjectPath]timing{}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	// Only include objects with fresh radio activity, never the entire BlueZ cache.
	seen := map[dbus.ObjectPath]props{}
loop:
	for {
		select {
		case <-timer.C:
			break loop
		case <-stop:
			break loop
		case ev := <-events:
			if ev == nil {
				return fmt.Errorf("D-Bus disconnected")
			}
			// Signals may already be queued from another client’s discovery.
			if ev.Sequence > discovery.ResponseSequence {
				collect(seen, ev, stats, time.Now())
			}
		}
	}
	printResults(seen, addresses, stats, start, time.Now(), confirmed)
	return nil
}

func collect(seen map[dbus.ObjectPath]props, ev *dbus.Signal, stats map[dbus.ObjectPath]timing, now time.Time) {
	if len(ev.Body) < 2 {
		return
	}
	var path dbus.ObjectPath
	var p props
	switch ev.Name {
	case manager + ".InterfacesAdded":
		path, _ = ev.Body[0].(dbus.ObjectPath)
		interfaces, _ := ev.Body[1].(map[string]props)
		p = interfaces[device]
	case properties + ".PropertiesChanged":
		if ev.Body[0] != device {
			return
		}
		path = ev.Path
		p, _ = ev.Body[1].(props)
	}

	if !strings.HasPrefix(string(path), adapter+"/dev_") {
		return
	}
	data, m := advertisement(p)
	if len(data) > 0 || len(m) > 0 {
		t := stats[path]
		t.record(now)
		stats[path] = t
	}
	if seen[path] == nil {
		seen[path] = props{}
	}
	for _, key := range []string{"ServiceData", "ManufacturerData", "RSSI"} {
		if v, ok := p[key]; ok {
			seen[path][key] = v
		}
	}
}

func advertisement(p props) ([]byte, []byte) {
	services, _ := p["ServiceData"].Value().(map[string]dbus.Variant)
	manufacturers, _ := p["ManufacturerData"].Value().(map[uint16]dbus.Variant)
	data, _ := services["0000fd3d-0000-1000-8000-00805f9b34fb"].Value().([]byte)
	m, _ := manufacturers[0x0969].Value().([]byte)
	return data, m
}

func printResults(seen map[dbus.ObjectPath]props, addresses bool, stats map[dbus.ObjectPath]timing, start, end time.Time, confirmed dbus.ObjectPath) {
	var rows []string
	for path, p := range seen {
		data, m := advertisement(p)
		if len(data) == 0 && len(m) == 0 {
			continue
		}
		rssi := "-"
		if n, ok := p["RSSI"].Value().(int16); ok {
			rssi = fmt.Sprint(n)
		}
		row := fmt.Sprintf("%-34s %s", decodeCandidate(data, m, path == confirmed), rssi)
		row += stats[path].summary(start, end)
		if addresses {
			row += " " + strings.ReplaceAll(strings.TrimPrefix(string(path), adapter+"/dev_"), "_", ":")
		}
		rows = append(rows, row)
	}
	slices.Sort(rows)
	fmt.Println("MODEL          °C    RH%   BAT%    RSSI   EVENTS  FIRST(s)    MAX(s)   TAIL(s)")
	for _, row := range rows {
		fmt.Println(row)
	}
	fmt.Printf("%d candidates\n", len(rows))
}

// https://github.com/OpenWonderLabs/SwitchBotAPI-BLE/blob/latest/devicetypes/meter.md
func decode(s, m []byte) string {
	return decodeCandidate(s, m, false)
}

func decodeCandidate(s, m []byte, confirmed bool) string {
	if len(s) == 0 {
		if confirmed && len(m) >= 11 {
			return displayReading("Unknown", nil, m)
		}
		return "Unknown"
	}
	id := s[0] & 0x7f
	// Device types: https://github.com/OpenWonderLabs/SwitchBotAPI-BLE#device-types
	var model string
	switch id {
	case 'T', 't':
		model = "Meter"
	case 'i', 'I':
		model = "MeterPlus"
	case 'w', 'W':
		model = "Outdoor"
	case '4', 0x14:
		model = "MeterPro"
	case '5', 0x15:
		model = "MeterProCO2"
	default:
		return fmt.Sprintf("Unknown(0x%02x)", id)
	}
	return displayReading(model, s, m)
}

func displayReading(model string, s, m []byte) string {
	battery := "-"
	if len(s) >= 3 && s[2]&127 <= 100 {
		battery = fmt.Sprint(s[2] & 127)
	}
	var d []byte
	if len(m) >= 11 {
		d = m[8:11]
	} else if len(s) >= 6 && (model == "Meter" || model == "MeterPlus") {
		d = s[3:6]
	}
	temp, rh := "-", "-"
	if len(d) == 3 && d[0]&15 <= 9 && d[2]&127 <= 99 {
		t := int(d[1]&127)*10 + int(d[0]&15)
		if d[1]&128 == 0 {
			t = -t
		}
		temp = fmt.Sprintf("%.1f", float64(t)/10)
		rh = fmt.Sprint(d[2] & 127)
	}
	return fmt.Sprintf("%-12s %5s %5s %6s", model, temp, rh, battery)
}

// timing tracks BlueZ notifications, not individual over-the-air packets.
type timing struct {
	count       int
	first, last time.Time
	longest     time.Duration
}

func (t *timing) record(now time.Time) {
	if t.count == 0 {
		t.first = now
	} else {
		t.longest = max(t.longest, now.Sub(t.last))
	}
	t.last = now
	t.count++
}

func (t timing) summary(start, end time.Time) string {
	gap := "-"
	if t.count >= 2 {
		gap = fmt.Sprintf("%.1f", t.longest.Seconds())
	}
	return fmt.Sprintf(" %8d %9.1f %9s %9.1f", t.count, t.first.Sub(start).Seconds(), gap, end.Sub(t.last).Seconds())
}
