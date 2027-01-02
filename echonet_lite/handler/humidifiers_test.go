package handler

import (
	"context"
	"echonet-list/internal/switchbot"
	"errors"
	"github.com/stretchr/testify/require"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type fakeHumidityPower struct {
	state         switchbot.HumidifierState
	err           error
	writes, reads int
	sendTarget    func(byte, byte) error
}

func (f *fakeHumidityPower) SetTarget(_ context.Context, before switchbot.HumidifierState, target byte) error {
	f.writes++
	return f.sendTarget(before.Mode, target)
}

func (f *fakeHumidityPower) Read(context.Context) (switchbot.HumidifierState, error) {
	f.reads++
	return f.state, f.err
}
func (f *fakeHumidityPower) Set(_ context.Context, epc, value byte) (switchbot.HumidifierState, error) {
	f.writes++
	if f.err == nil {
		if epc == 0x80 {
			f.state.On = value == 0x30
		} else if epc == 0xf0 {
			f.state.Mode = value
		} else {
			f.state.Level = value
		}
	}
	return f.state, f.err
}

func TestHumidifierGateway(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	d := h.data
	l := NewDeviceLocations(filepath.Join(t.TempDir(), "loc.json"))
	d.sensorLocations = l
	c := &CommunicationHandler{ctx: t.Context(), dataAccessor: d, deviceLocations: l}
	mocks := []*fakeHumidityPower{{state: switchbot.HumidifierState{On: true, Mode: 6}}, {state: switchbot.HumidifierState{On: true, Level: 0x70}}}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, mocks[0]}, 2: {"Room", []byte{66}, mocks[1]}})
	d.RegisterSensors([]byte{1, 2})
	for i, m := range mocks {
		n := byte(i + 1)
		dev := humidifierDevice(n)
		require.True(t, d.IsOffline(dev))
		_, ok := d.GetProperty(dev, 0x80)
		require.False(t, ok)
		_, err = d.syncPower(t.Context(), dev, nil)
		require.NoError(t, err)
		require.False(t, d.IsOffline(dev))
		require.False(t, d.HasEPCInPropertyMap(dev, GetPropertyMap, 0xb4))
		_, hasHumidity := d.GetProperty(dev, 0xb4)
		require.False(t, hasHumidity)
		expected := []map[EPCType][]byte{
			{0xc1: nil, 0xf0: {6}},
			{0xc1: {0x70}, 0xf0: nil},
		}
		for epc, want := range expected[i] {
			prop, found := d.GetProperty(dev, epc)
			require.True(t, found)
			require.Equal(t, want, prop.EDT)
			require.True(t, d.HasEPCInPropertyMap(dev, GetPropertyMap, epc))
			require.Equal(t, epc == 0xc1 || i == 0, d.HasEPCInPropertyMap(dev, SetPropertyMap, epc))
		}
		require.Zero(t, m.writes)
		require.True(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0x80))
		require.True(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0xc1))
		for _, props := range []Properties{nil, {{EPC: 0x80, EDT: []byte{0}}}, {{EPC: 0x80, EDT: []byte{0x31}}, {EPC: 0x81, EDT: []byte{10}}}, {{EPC: 0xc1, EDT: []byte{0x71}}}, {{EPC: 0xc0, EDT: []byte{50}}}} {
			_, err = c.SetProperties(dev, props)
			require.Error(t, err)
		}
		_, err = c.SetProperties(dev, Properties{{EPC: 0x81, EDT: []byte{11 + n}}})
		require.NoError(t, err)
		loc, _ := d.GetProperty(sensorPair(n)[0], 0x81)
		require.Equal(t, []byte{0}, loc.EDT)
		loc, _ = d.GetProperty(dev, 0x81)
		require.Equal(t, []byte{11 + n}, loc.EDT)
		require.Zero(t, m.writes)
		_, err = c.SetProperties(dev, Properties{{EPC: 0xc1, EDT: []byte{0x32}}})
		require.NoError(t, err)
		require.Equal(t, byte(0x32), m.state.Level)
		_, err = c.SetProperties(dev, Properties{{EPC: 0x80, EDT: []byte{0x31}}})
		require.NoError(t, err)
		require.Equal(t, 2, m.writes)
		m.err = errors.New("offline")
		_, err = c.SetProperties(dev, Properties{{EPC: 0x80, EDT: []byte{0x30}}})
		require.Error(t, err)
		require.True(t, d.IsOffline(dev))
		power, _ := d.GetProperty(dev, 0x80)
		require.Equal(t, []byte{0x31}, power.EDT)
		m.err = nil
	}
	require.NoError(t, c.UpdateProperties(FilterCriteria{}, true))
	for i, m := range mocks {
		require.False(t, d.IsOffline(humidifierDevice(byte(i+1))))
		require.Equal(t, 3, m.writes)
		require.Equal(t, 2, m.reads)
	}
}

func TestVirtualHumidifierHumidityDoesNotSurviveRestart(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Room", []byte{10}, &fakeHumidityPower{}}})
	dev := humidifierDevice(1)
	// Simulate the previous gateway, which also excluded its node from devices.json.
	h.data.RegisterProperties(dev, Properties{{EPC: 0xb4, EDT: []byte{42}}})
	_, ok := h.data.GetProperty(dev, 0xb4)
	require.True(t, ok)
	path := filepath.Join(t.TempDir(), "devices.json")
	require.NoError(t, h.data.devices.SaveToFile(path))
	restored := NewDevices()
	require.NoError(t, restored.LoadFromFile(path))
	require.False(t, restored.HasIP(dev.IP))
}

func TestNativeHumidifierSetMap(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	fake := &fakeHumidityPower{state: switchbot.HumidifierState{On: true, Mode: 6}}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, fake}})
	c := &CommunicationHandler{ctx: t.Context(), dataAccessor: h.data}
	dev := humidifierDevice(1)
	set := func(v byte) error {
		_, err := c.SetProperties(dev, Properties{{EPC: 0xf0, EDT: []byte{v}}})
		return err
	}
	require.Error(t, set(3))
	_, err = h.data.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	require.Error(t, set(8))
	require.NoError(t, set(3))
	require.Equal(t, byte(3), fake.state.Mode)
	require.Equal(t, 1, fake.writes)
}

func TestUnconfirmedModeKeepsReportedStateOnline(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	fake := &fakeHumidityPower{state: switchbot.HumidifierState{On: true, Mode: 5, Level: 0x70}}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, fake}})
	dev := humidifierDevice(1)
	_, err = h.data.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	fake.err = switchbot.ErrDifferentState
	_, err = h.data.syncPower(t.Context(), dev, &Property{EPC: 0xf0, EDT: []byte{6}})
	require.ErrorIs(t, err, switchbot.ErrDifferentState)
	require.False(t, h.data.IsOffline(dev))
	p, ok := h.data.GetProperty(dev, 0xf0)
	require.True(t, ok)
	require.Equal(t, []byte{5}, p.EDT)
	require.Equal(t, 1, fake.writes)
}

func TestHumidifierTargetPermissions(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	fake := &fakeHumidityPower{state: switchbot.HumidifierState{On: true, Mode: 6}}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, fake}})
	d := h.data
	dev := humidifierDevice(1)
	check := func(want bool) {
		require.Equal(t, want, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0xc0))
		require.False(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0xc5))
	}
	poll := func() { _, err := d.syncPower(t.Context(), dev, nil); require.NoError(t, err) }
	ble := switchbot.HumidifierReading{On: true, Mode: 6, Target: 50, Water: 1}
	d.UpdateHumidifierBLE(1, &ble)
	check(false)
	poll()
	check(true)
	ble.Mode = 5
	d.UpdateHumidifierBLE(1, &ble)
	check(false)
	fake.state.Mode = 5
	poll()
	check(true)
	fake.state.On = false
	poll()
	check(false)
	fake.state.On = true
	poll()
	check(true)
	d.UpdateHumidifierBLE(1, nil)
	check(false)
}

func TestTargetRequiresBLEConfirmation(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	fake := &fakeHumidityPower{state: switchbot.HumidifierState{On: true, Mode: 6}}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, fake}})
	d := h.data
	dev := humidifierDevice(1)
	c := &CommunicationHandler{ctx: t.Context(), dataAccessor: d}
	set := func(target byte) error {
		_, err := c.SetProperties(dev, Properties{{EPC: 0xc0, EDT: []byte{target}}})
		return err
	}
	_, err = d.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	require.Error(t, set(55))
	ble := switchbot.HumidifierReading{On: true, Mode: 6, Target: 50, Water: 1}
	d.UpdateHumidifierBLE(1, &ble)
	require.Error(t, set(0x70))
	require.NoError(t, set(50))
	fake.err = errors.New("status unavailable")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = d.setHumidifierTarget(cancelled, dev, 55)
	require.Error(t, err)
	require.False(t, d.IsOffline(dev))
	require.Error(t, set(55))
	require.True(t, d.IsOffline(dev))
	fake.err = nil
	require.Error(t, set(55))
	_, err = d.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	require.False(t, d.IsOffline(dev))
	fake.state.Mode = 5
	require.Error(t, set(55))
	fake.state.Mode = 6
	require.Zero(t, fake.writes)
	fake.sendTarget = func(mode, target byte) error {
		require.Equal(t, byte(6), mode)
		require.Equal(t, byte(55), target)
		ble.Target = 55
		d.UpdateHumidifierBLE(1, &ble)
		return errors.New("lost POST response")
	}
	require.NoError(t, set(55))
	require.Equal(t, 1, fake.writes)
	fake.sendTarget = func(mode, target byte) error {
		d.UpdateHumidifierBLE(1, nil)
		return nil
	}
	require.ErrorIs(t, set(50), switchbot.ErrDifferentState)
	require.False(t, d.IsOffline(dev))
	require.Equal(t, 2, fake.writes)
}

func TestTargetWaitsForFreshAdvertisement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, confirm := range []bool{true, false} {
			h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
			require.NoError(t, err)
			fake := &fakeHumidityPower{state: switchbot.HumidifierState{On: true, Mode: 5}}
			h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, fake}})
			d := h.data
			dev := humidifierDevice(1)
			_, err = d.syncPower(t.Context(), dev, nil)
			require.NoError(t, err)
			ble := switchbot.HumidifierReading{On: true, Mode: 5, Target: 50, Water: 1}
			d.UpdateHumidifierBLE(1, &ble)
			fake.sendTarget = func(mode, target byte) error {
				require.Equal(t, byte(5), mode)
				go func() {
					time.Sleep(time.Second)
					ble.Water = 2
					d.UpdateHumidifierBLE(1, &ble)
					if confirm {
						time.Sleep(time.Second)
						ble.Target = int(target)
						d.UpdateHumidifierBLE(1, &ble)
					}
				}()
				return nil
			}
			_, err = d.setHumidifierTarget(t.Context(), dev, 55)
			if confirm {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, switchbot.ErrDifferentState)
			}
			require.Equal(t, 1, fake.writes)
			require.False(t, d.IsOffline(dev))
			h.Close()
		}
	})
}

func TestPeriodicRefreshSkipsOnlyBusyHumidifier(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	h.comm = &CommunicationHandler{ctx: t.Context(), dataAccessor: h.data}
	busy, other := &fakeHumidityPower{}, &fakeHumidityPower{}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {Name: "Busy", Power: busy}, 2: {Name: "Other", Power: other}})
	dev := humidifierDevice(1)
	require.NoError(t, h.UpdatePeriodicProperties(true))
	require.False(t, h.data.IsOffline(dev))
	m := h.data.humidifiers[dev.EOJ]
	func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		require.NoError(t, h.UpdatePeriodicProperties(true))
		require.Equal(t, 1, busy.reads)
		require.Equal(t, 2, other.reads)
		require.False(t, h.data.IsOffline(dev))

		// Manual refreshes (including all-device requests) and writes still report contention.
		require.ErrorIs(t, h.UpdateProperties(FilterCriteria{}, true), errHumidifierBusy)
		_, err := h.comm.SetProperties(dev, Properties{{EPC: 0x80, EDT: []byte{0x30}}})
		require.ErrorIs(t, err, errHumidifierBusy)
		_, err = h.comm.SetProperties(dev, Properties{{EPC: 0xc0, EDT: []byte{50}}})
		require.ErrorIs(t, err, errHumidifierBusy)
		require.Zero(t, busy.writes)

		other.err = errors.New("status unavailable")
		require.ErrorIs(t, h.UpdatePeriodicProperties(true), other.err)
		require.True(t, h.data.IsOffline(humidifierDevice(2)))
	}()
	other.err = nil
	require.NoError(t, h.UpdatePeriodicProperties(true))
	require.Equal(t, 2, busy.reads)
	require.False(t, h.data.IsOffline(humidifierDevice(2)))
}
