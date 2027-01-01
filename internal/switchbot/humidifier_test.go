package switchbot

import (
	"context"
	"encoding/json"
	"errors"
	api "github.com/nasa9084/go-switchbot/v5"
	"github.com/stretchr/testify/require"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

type fakeCloud struct {
	statuses []api.DeviceStatus
	commands []api.DeviceCommandRequest
	reads    int
	postErr  error
}

func (c *fakeCloud) Status(ctx context.Context, id string) (api.DeviceStatus, error) {
	c.reads++
	return c.statuses[min(c.reads, len(c.statuses))-1], nil
}
func (c *fakeCloud) Command(ctx context.Context, id string, cmd api.Command) error {
	c.commands = append(c.commands, cmd.Request())
	return c.postErr
}

func TestHumidifierPower(t *testing.T) {
	for _, typ := range []api.PhysicalDeviceType{api.Humidifier, api.EvaporativeHumidifier} {
		t.Run(string(typ), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				off := api.DeviceStatus{ID: "aabbccddeeff", Type: typ, Power: "off"}
				on := off
				on.Power = "on"
				c := &fakeCloud{statuses: []api.DeviceStatus{off, on, on, on, off}}
				h := Humidifier{id: "AABBCCDDEEFF", client: c}
				v, err := h.Set(t.Context(), 0x80, 0x30)
				require.NoError(t, err)
				require.True(t, v.On)
				require.Equal(t, 2, c.reads)
				_, err = h.Set(t.Context(), 0x80, 0x30)
				require.NoError(t, err)
				require.Len(t, c.commands, 1)
				c.postErr = errors.New("lost response")
				v, err = h.Set(t.Context(), 0x80, 0x31)
				require.NoError(t, err)
				require.False(t, v.On)
				require.Equal(t, 5, c.reads)
				require.Len(t, c.commands, 2)
				require.Equal(t, "turnOn", c.commands[0].Command)
				require.Equal(t, "turnOff", c.commands[1].Command)
			})
		})
	}
}

func TestHumidifierGuard(t *testing.T) {
	for _, s := range []api.DeviceStatus{{ID: "other", Type: api.Humidifier, Power: "on"}, {ID: "a", Type: "Lock", Power: "on"}, {ID: "a", Type: api.Humidifier, Power: "unknown"}, {ID: "a", Type: api.Humidifier, Power: "on", OnlineStatus: api.CleanerOffline}} {
		c := &fakeCloud{statuses: []api.DeviceStatus{s}}
		h := Humidifier{id: "a", client: c}
		_, err := h.Set(t.Context(), 0x80, 0x31)
		require.Error(t, err)
		require.Empty(t, c.commands)
	}
	c := &fakeCloud{statuses: []api.DeviceStatus{{ID: "a", Type: api.Humidifier, Power: "off"}}}
	h := Humidifier{id: "a", client: c}
	_, err := h.Set(t.Context(), 0xc1, 0x31)
	require.ErrorIs(t, err, ErrPowerOff)
	require.Empty(t, c.commands)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := h.Set(ctx, 0x80, 0x30)
		require.ErrorIs(t, err, ErrDifferentState)
		require.Len(t, c.commands, 1)
		require.Equal(t, 3, c.reads)
	})
}

func TestHumidifierLevels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			level     byte
			mode, eff int
			param     string
		}{{0x31, 3, 34, "101"}, {0x32, 2, 67, "102"}, {0x33, 1, 100, "103"}, {0x70, 5, 0, "auto"}} {
			for _, evap := range []bool{false, true} {
				status := api.DeviceStatus{ID: "a", Power: "on", Type: api.Humidifier, Humidity: 42}
				param := tc.param
				if evap {
					status.Type = api.EvaporativeHumidifier
					param = `{"mode":` + strconv.Itoa(tc.mode) + "}"
				}
				after := status
				after.IsAuto = tc.level == 0x70
				after.NebulizationEfficiency = tc.eff
				require.NoError(t, json.Unmarshal([]byte(strconv.Itoa(tc.mode)), &after.Mode))
				c := &fakeCloud{statuses: []api.DeviceStatus{status, after}}
				h := Humidifier{id: "a", client: c}
				v, err := h.Set(t.Context(), 0xc1, tc.level)
				require.NoError(t, err)
				require.Equal(t, tc.level, v.Level)
				require.Equal(t, 2, c.reads)
				require.Equal(t, []api.DeviceCommandRequest{{Command: "setMode", CommandType: "command", Parameter: param}}, c.commands)
			}
		}
	})
}

func TestHumidifierUnconfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, postErr := range []error{nil, errors.New("response lost")} {
			c := &fakeCloud{statuses: []api.DeviceStatus{{ID: "a", Type: api.Humidifier, Power: "off"}, {}}, postErr: postErr}
			h := Humidifier{id: "a", client: c}
			_, err := h.Set(t.Context(), 0x80, 0x30)
			if postErr == nil {
				require.ErrorIs(t, err, ErrUnconfirmed)
			} else {
				require.EqualError(t, err, "SwitchBot command failed; result unconfirmed")
			}
			require.Len(t, c.commands, 1)
			require.Equal(t, 4, c.reads)
		}
	})
}

func TestNativeHumidifierModes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for mode, level := range []byte{0, 0x33, 0x32, 0x31, 0, 0x70, 0, 0} {
			if mode == 0 {
				continue
			}
			before := api.DeviceStatus{ID: "a", Type: api.EvaporativeHumidifier, Power: "on"}
			after := before
			require.NoError(t, json.Unmarshal([]byte(strconv.Itoa(mode)), &after.Mode))
			c := &fakeCloud{statuses: []api.DeviceStatus{before, after}}
			h := Humidifier{id: "a", client: c}
			state, err := h.Set(t.Context(), 0xf0, byte(mode))
			require.NoError(t, err)
			require.Equal(t, level, state.Level)
			require.Equal(t, byte(mode), state.Mode)
			require.Len(t, c.commands, 1)
			require.Equal(t, `{"mode":`+strconv.Itoa(mode)+"}", c.commands[0].Parameter)
			_, err = h.Set(t.Context(), 0xf0, byte(mode))
			require.NoError(t, err)
			require.Len(t, c.commands, 1)
		}
		for _, tc := range []struct {
			typ   api.PhysicalDeviceType
			power api.PowerState
			mode  byte
		}{
			{api.Humidifier, "on", 6}, {api.EvaporativeHumidifier, "off", 1}, {api.EvaporativeHumidifier, "on", 8},
		} {
			c := &fakeCloud{statuses: []api.DeviceStatus{{ID: "a", Type: tc.typ, Power: tc.power}}}
			h := Humidifier{id: "a", client: c}
			_, err := h.Set(t.Context(), 0xf0, tc.mode)
			require.Error(t, err)
			require.Empty(t, c.commands)
		}
	})
}

func TestHumidifierDifferentState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		status := api.DeviceStatus{ID: "a", Type: api.EvaporativeHumidifier, Power: "on"}
		require.NoError(t, json.Unmarshal([]byte("5"), &status.Mode))
		changed := status
		require.NoError(t, json.Unmarshal([]byte("7"), &changed.Mode))
		for _, postErr := range []error{nil, errors.New("timeout")} {
			c := &fakeCloud{statuses: []api.DeviceStatus{status, status, changed, {}}, postErr: postErr}
			h := Humidifier{id: "a", client: c}
			state, err := h.Set(t.Context(), 0xf0, 6)
			require.ErrorIs(t, err, ErrDifferentState)
			require.Equal(t, byte(7), state.Mode)
			require.Len(t, c.commands, 1)
			require.Equal(t, 4, c.reads)
		}
	})
}

func TestEvaporativeDryingAfterTurnOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		running := api.DeviceStatus{ID: "a", Type: api.EvaporativeHumidifier, Power: "on"}
		require.NoError(t, json.Unmarshal([]byte("5"), &running.Mode))
		drying := running
		require.NoError(t, json.Unmarshal([]byte("8"), &drying.Mode))
		c := &fakeCloud{statuses: []api.DeviceStatus{running, running, running, drying}}
		h := Humidifier{id: "a", client: c}
		state, err := h.Set(t.Context(), 0x80, 0x31)
		require.NoError(t, err)
		require.False(t, state.On)
		require.Equal(t, byte(8), state.Mode)
		require.Zero(t, state.Level)
		require.Len(t, c.commands, 1)
		require.Equal(t, "turnOff", c.commands[0].Command)
		// Polling and repeated OFF must not restart or interrupt the drying cycle.
		polled, err := h.Read(t.Context())
		require.NoError(t, err)
		require.Equal(t, state, polled)
		_, err = h.Set(t.Context(), 0x80, 0x31)
		require.NoError(t, err)
		_, err = h.Set(t.Context(), 0xf0, 5)
		require.ErrorIs(t, err, ErrPowerOff)
		require.Len(t, c.commands, 1)
		c.statuses = []api.DeviceStatus{drying, drying, running}
		c.reads = 0
		state, err = h.Set(t.Context(), 0x80, 0x30)
		require.NoError(t, err)
		require.True(t, state.On)
		require.Equal(t, byte(5), state.Mode)
		require.Len(t, c.commands, 2)
		require.Equal(t, "turnOn", c.commands[1].Command)
	})
}
