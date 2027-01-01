package switchbot

import (
	"context"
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

func Scan(duration time.Duration, addresses bool, addr net.HardwareAddr) error {
	var confirmed dbus.ObjectPath
	if len(addr) == 6 {
		confirmed = dbus.ObjectPath(adapter + "/dev_" + strings.ToUpper(strings.ReplaceAll(addr.String(), ":", "_")))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	stats := map[dbus.ObjectPath]timing{}
	seen := map[dbus.ObjectPath]props{}
	var start time.Time
	err := discover(ctx, func() { start = time.Now() }, duration, func(ev *dbus.Signal) { collect(seen, ev, stats, time.Now()) })
	if err == nil {
		printResults(seen, addresses, stats, start, time.Now(), confirmed)
	}
	return err
}

func discover(ctx context.Context, started func(), duration time.Duration, receive func(*dbus.Signal)) error {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer c.Close()
	events := make(chan *dbus.Signal, 256)
	c.Signal(events)
	for _, iface := range []string{manager, properties} {
		if err := c.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.bluez"), dbus.WithMatchInterface(iface)); err != nil {
			return err
		}
	}
	if err := c.AddMatchSignalContext(ctx, dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, "org.bluez")); err != nil {
		return err
	}
	a := c.Object("org.bluez", adapter)
	filter := props{"Transport": dbus.MakeVariant("le"), "DuplicateData": dbus.MakeVariant(true)}
	if err := a.CallWithContext(ctx, "org.bluez.Adapter1.SetDiscoveryFilter", 0, filter).Err; err != nil {
		return err
	}
	discovery := a.CallWithContext(ctx, "org.bluez.Adapter1.StartDiscovery", 0)
	if err := discovery.Err; err != nil {
		return fmt.Errorf("start discovery (check bluetoothctl show): %w", err)
	}
	// Closing our private bus connection releases the discovery session.
	started()
	var timeout <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(duration)
		defer timer.Stop()
		timeout = timer.C
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.Context().Done():
			return fmt.Errorf("D-Bus disconnected")
		case <-timeout:
			return nil
		case ev := <-events:
			if ev == nil {
				return fmt.Errorf("D-Bus disconnected")
			}
			// Signals may already be queued from another client’s discovery.
			if ev.Sequence > discovery.ResponseSequence {
				if ev.Name == "org.freedesktop.DBus.NameOwnerChanged" {
					return fmt.Errorf("BlueZ restarted")
				}
				if ev.Path == adapter && ev.Name == properties+".PropertiesChanged" && len(ev.Body) >= 2 {
					changed, _ := ev.Body[1].(props)
					if changed["Discovering"].Value() == false || changed["Powered"].Value() == false {
						return fmt.Errorf("Bluetooth discovery stopped")
					}
				}
				receive(ev)
			}
		}
	}

}

func collect(seen map[dbus.ObjectPath]props, ev *dbus.Signal, stats map[dbus.ObjectPath]timing, now time.Time) {
	path, p := deviceUpdate(ev)
	if path == "" {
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
	if len(s) == 0 && (!confirmed || len(m) < 11) {
		return "Unknown"
	}
	model := meterModel(s)
	if len(s) == 0 {
		model = "Unknown"
	} else if model == "" {
		return fmt.Sprintf("Unknown(0x%02x)", s[0]&0x7f)
	}
	battery := "-"
	if level, ok := meterBattery(s); ok {
		battery = fmt.Sprint(level)
	}
	temp, rh := "-", "-"
	if reading, ok := measurement(model, s, m); ok {
		temp = fmt.Sprintf("%.1f", float64(reading.Tenths)/10)
		rh = fmt.Sprint(reading.Humidity)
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

func deviceUpdate(ev *dbus.Signal) (dbus.ObjectPath, props) {
	if len(ev.Body) < 2 {
		return "", nil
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
			return "", nil
		}
		path = ev.Path
		p, _ = ev.Body[1].(props)
	}

	if !strings.HasPrefix(string(path), adapter+"/dev_") {
		return "", nil
	}
	return path, p
}

func meterModel(s []byte) string {
	if len(s) == 0 {
		return ""
	}
	id := s[0] & 0x7f
	// Device types: https://github.com/OpenWonderLabs/SwitchBotAPI-BLE#device-types
	var model string
	switch id {
	case 'v', 'V':
		model = "Hub2"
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
		return ""
	}
	return model
}

func meterBattery(s []byte) (byte, bool) {
	if len(s) < 3 {
		return 0, false
	}
	model := meterModel(s)
	level := s[2] & 127
	return level, model != "" && model != "Hub2" && level <= 100
}

type Reading struct {
	Tenths   int16
	Humidity byte
}

func measurement(model string, s, m []byte) (Reading, bool) {
	if model == "" {
		return Reading{}, false
	}
	var d []byte
	if model == "Hub2" {
		// Hub 2 places temperature and RH after the light/status byte.
		if len(m) < 16 {
			return Reading{}, false
		}
		d = m[13:16]
		if d[0]&15 == 0 && d[1]&127 == 0 && d[2]&127 == 0 {
			return Reading{}, false
		}
	} else if len(m) >= 11 {
		d = m[8:11]
	} else if len(s) >= 6 && (model == "Meter" || model == "MeterPlus") {
		d = s[3:6]
	}

	if len(d) == 3 && d[0]&15 <= 9 && (d[2]&127 <= 99 || (model == "Hub2" && d[2]&127 == 100)) {
		t := int(d[1]&127)*10 + int(d[0]&15)
		if d[1]&128 == 0 {
			t = -t
		}
		return Reading{int16(t), d[2] & 127}, true
	}
	return Reading{}, false
}
