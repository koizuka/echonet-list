package handler

import (
	"context"
	"echonet-list/internal/switchbot"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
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

func TestBlindControl(t *testing.T) {
	h, err := NewECHONETLiteHandler(t.Context(), ECHONETLieHandlerOptions{TestMode: true})
	require.NoError(t, err)
	defer h.Close()
	d := h.data
	c := &CommunicationHandler{dataAccessor: d, ctx: t.Context()}
	calls := 0
	set := func(n, p byte) error {
		_, err := c.SetProperties(blindDevice(n), Properties{{EPC: 0xf5, EDT: []byte{p}}})
		return err
	}
	d.RegisterCatalog(nil, []byte{1, 2})
	require.False(t, d.HasEPCInPropertyMap(blindDevice(2), SetPropertyMap, 0xf5))
	d.ConfigureBlind(2, func(ctx context.Context, p byte) error {
		calls++
		require.Error(t, set(2, 0))
		d.UpdateBlind(2, switchbot.BlindReading{Position: p, Calibrated: true})
		return nil
	})
	d.RegisterCatalog(nil, []byte{1, 2})
	require.Error(t, set(1, 50))
	require.Error(t, set(2, 50))
	d.UpdateBlind(2, switchbot.BlindReading{})
	require.Error(t, set(2, 50))
	v := switchbot.BlindReading{Position: 36, Calibrated: true, Moving: true}
	d.UpdateBlind(2, v)
	require.Error(t, set(2, 50))
	v.Moving = false
	d.UpdateBlind(2, v)
	require.Error(t, set(2, 101))
	require.NoError(t, set(2, 36))
	require.Zero(t, calls)
	require.NoError(t, set(2, 35))
	require.Equal(t, 1, calls)
	d.blindControls[2].at = time.Now().Add(-time.Minute)
	require.Error(t, set(2, 36))
	d.ConfigureBlind(2, func(ctx context.Context, p byte) error { calls++; return nil })
	d.UpdateBlind(2, v)
	ctx, cancel := context.WithCancel(t.Context())
	c.ctx = ctx
	d.blindControls[2].send = func(ctx context.Context, p byte) error { calls++; cancel(); return nil }
	require.Error(t, set(2, 35))
	require.Equal(t, 2, calls)
	require.False(t, d.IsOffline(blindDevice(2)))
}
