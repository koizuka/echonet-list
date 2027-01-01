package switchbot

import (
	"context"
	"errors"
	"testing"
	"time"

	api "github.com/nasa9084/go-switchbot/v5"
	"github.com/stretchr/testify/require"
)

type fakeCloud struct {
	status   api.DeviceStatus
	err      error
	commands []string
	readErr  error
}

func (c *fakeCloud) Status(ctx context.Context, id string) (api.DeviceStatus, error) {
	return c.status, c.readErr
}
func (c *fakeCloud) Command(ctx context.Context, id string, cmd api.Command) error {
	name := cmd.Request().Command
	c.commands = append(c.commands, name)
	if c.err == nil {
		if name == "turnOn" {
			c.status.Power = "on"
		} else {
			c.status.Power = "off"
		}
	}
	return c.err
}

func TestHumidifierPower(t *testing.T) {
	for _, typ := range []api.PhysicalDeviceType{api.Humidifier, api.EvaporativeHumidifier} {
		t.Run(string(typ), func(t *testing.T) {
			c := &fakeCloud{status: api.DeviceStatus{ID: "aabbccddeeff", Type: typ, Power: "off"}}
			h := Humidifier{id: "AABBCCDDEEFF", client: c}
			on, err := h.Read(t.Context())
			require.NoError(t, err)
			require.False(t, on)
			require.Empty(t, c.commands)
			require.NoError(t, h.Set(t.Context(), true))
			require.NoError(t, h.Set(t.Context(), true))
			require.NoError(t, h.Set(t.Context(), false))
			require.Equal(t, []string{"turnOn", "turnOff"}, c.commands)
		})
	}
}

func TestHumidifierGuard(t *testing.T) {
	for _, s := range []api.DeviceStatus{{ID: "other", Type: api.Humidifier, Power: "on"}, {ID: "a", Type: "Lock", Power: "on"}, {ID: "a", Type: api.Humidifier, Power: "unknown"}, {ID: "a", Type: api.Humidifier, Power: "on", OnlineStatus: api.CleanerOffline}} {
		c := &fakeCloud{status: s}
		h := Humidifier{id: "a", client: c}
		require.Error(t, h.Set(t.Context(), false))
		require.Empty(t, c.commands)
	}
	c := &fakeCloud{status: api.DeviceStatus{ID: "a", Type: api.Humidifier, Power: "on"}, err: errors.New("failed")}
	h := Humidifier{id: "a", client: c}
	require.Error(t, h.Set(t.Context(), false))
	require.Len(t, c.commands, 1)
	c.err = nil
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, h.Set(ctx, false), context.DeadlineExceeded)
	require.Len(t, c.commands, 2)
}
