package handler

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeHumidityPower struct {
	on     bool
	err    error
	writes int
}

func (f *fakeHumidityPower) Read(context.Context) (bool, error) { return f.on, f.err }
func (f *fakeHumidityPower) Set(_ context.Context, on bool) error {
	f.writes++
	if f.err == nil {
		f.on = on
	}
	return f.err
}

func TestHumidifierGateway(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	d := h.data
	l := NewDeviceLocations(filepath.Join(t.TempDir(), "loc.json"))
	d.sensorLocations = l
	c := &CommunicationHandler{ctx: t.Context(), dataAccessor: d, deviceLocations: l}
	first, second := &fakeHumidityPower{on: true}, &fakeHumidityPower{}
	h.ConfigureHumidifiers(map[byte]Humidifier{1: {"Living", []byte{10}, first}, 2: {"Room", []byte{66}, second}})
	d.RegisterSensors([]byte{1})
	dev := humidifierDevice(1)
	require.True(t, d.IsOffline(dev))
	_, ok := d.GetProperty(dev, 0x80)
	require.False(t, ok)
	_, err = d.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	require.False(t, d.IsOffline(dev))
	require.Zero(t, first.writes)
	require.True(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0x80))
	for _, props := range []Properties{nil, {{EPC: 0x80, EDT: []byte{0}}}, {{EPC: 0x80, EDT: []byte{0x31}}, {EPC: 0x81, EDT: []byte{10}}}, {{EPC: 0xc1, EDT: []byte{0x31}}}} {
		_, err = c.SetProperties(dev, props)
		require.Error(t, err)
	}
	_, err = c.SetProperties(dev, Properties{{EPC: 0x81, EDT: []byte{11}}})
	require.NoError(t, err)
	loc, _ := d.GetProperty(sensorPair(1)[0], 0x81)
	require.Equal(t, []byte{0}, loc.EDT)
	require.Zero(t, first.writes)
	_, err = c.SetProperties(dev, Properties{{EPC: 0x80, EDT: []byte{0x31}}})
	require.NoError(t, err)
	require.Equal(t, 1, first.writes)
	require.Zero(t, second.writes)
	first.err = errors.New("offline")
	_, err = c.SetProperties(dev, Properties{{EPC: 0x80, EDT: []byte{0x30}}})
	require.Error(t, err)
	require.True(t, d.IsOffline(dev))
	power, _ := d.GetProperty(dev, 0x80)
	require.Equal(t, []byte{0x31}, power.EDT)
	first.err = nil
	_, err = d.syncPower(t.Context(), dev, nil)
	require.NoError(t, err)
	require.False(t, d.IsOffline(dev))
	require.Equal(t, 2, first.writes)
}
