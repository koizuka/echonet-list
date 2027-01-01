package handler

import (
	"echonet-list/internal/switchbot"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBlind(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	d := h.data
	d.RegisterCatalog([]byte{1}, []byte{2})
	dev := blindDevice(2)
	require.False(t, d.IsKnownDevice(sensorPair(2)[0]))
	require.True(t, d.IsOffline(dev))
	require.True(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0x81))
	require.False(t, d.HasEPCInPropertyMap(dev, SetPropertyMap, 0x80))
	for _, tt := range [][3]byte{{0, 1, 0}, {36, 1, 72}, {50, 2, 100}, {64, 3, 72}, {100, 3, 0}} {
		d.UpdateBlind(2, switchbot.BlindReading{Position: tt[0], Calibrated: true})
		require.False(t, d.IsOffline(dev))
		for i, epc := range []EPCType{0xf0, 0xf1} {
			p, ok := d.GetProperty(dev, epc)
			require.True(t, ok)
			require.Equal(t, []byte{tt[i+1]}, p.EDT)
		}
	}
	d.UpdateBlind(2, switchbot.BlindReading{Battery: 87, Light: 9, Moving: true})
	for epc, want := range map[EPCType]byte{0xf0: 4, 0xf2: 87, 0xf3: 9, 0xf4: 1} {
		p, ok := d.GetProperty(dev, epc)
		require.True(t, ok)
		require.Equal(t, []byte{want}, p.EDT)
	}
	p, _ := d.GetProperty(dev, 0xf1)
	require.Empty(t, p.EDT)
	d.ExpireBlind(2)
	require.True(t, d.IsOffline(dev))
}
