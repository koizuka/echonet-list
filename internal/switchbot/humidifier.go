package switchbot

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	api "github.com/nasa9084/go-switchbot/v5"
)

// Appliance access is opt-in by physical ID. Discovery never grants write access.
type HumidifierConfig struct {
	Instance int    `toml:"instance"`
	Location string `toml:"location"`
	Name     string `toml:"name"`
}

type deviceAPI interface {
	Status(context.Context, string) (api.DeviceStatus, error)
	Command(context.Context, string, api.Command) error
}

type Humidifier struct {
	id     string
	client deviceAPI
}

func NewHumidifiers(credentials string, entries map[string]HumidifierConfig) (map[int]*Humidifier, error) {
	client, err := newClient(credentials)
	if err != nil {
		return nil, err
	}
	result := map[int]*Humidifier{}
	used := map[string]bool{}
	for raw, c := range entries {
		id := address(raw)
		if b, err := hex.DecodeString(id); err != nil || len(b) != 6 || used[id] || c.Instance < 1 || c.Instance > 127 || result[c.Instance] != nil {
			return nil, errors.New("invalid or duplicate SwitchBot humidifier configuration")
		}
		used[id] = true
		result[c.Instance] = &Humidifier{id: id, client: client.Device()}
	}
	return result, nil
}

// HumidifierState.On indicates humidification, excluding post-stop drying. Zero Level means that the
// current mode has no C1 equivalent. Mode preserves the native evaporative mode.
type HumidifierState struct {
	On          bool
	Level       byte
	Mode        byte
	evaporative bool
}

// The SDK decodes a numeric Mode but exposes no integer accessor. Compare
// against SDK-decoded constants without relying on private fields.
var evaporativeModes = func() map[api.Mode]byte {
	modes := map[api.Mode]byte{}
	for i := 1; i <= 8; i++ {
		var m api.Mode
		if json.Unmarshal([]byte(strconv.Itoa(i)), &m) == nil {
			modes[m] = byte(i)
		}
	}
	return modes
}()

func (h *Humidifier) Read(ctx context.Context) (HumidifierState, error) {
	s, err := h.client.Status(ctx, h.id)
	if err != nil || !strings.EqualFold(s.ID, h.id) || (s.Type != api.Humidifier && s.Type != api.EvaporativeHumidifier) || s.OnlineStatus == api.CleanerOffline {
		return HumidifierState{}, errors.New("SwitchBot humidifier status unavailable")
	}
	v := HumidifierState{evaporative: s.Type == api.EvaporativeHumidifier}
	switch strings.ToLower(string(s.Power)) {
	case "on":
		v.On = true
	case "off":
	default:
		return HumidifierState{}, errors.New("unknown SwitchBot power state")
	}
	if v.evaporative {
		v.Mode = evaporativeModes[s.Mode]
		// SwitchBot still reports power=on while the filter dries after turnOff.
		// Keep the mode visible, but confirm and expose the humidification switch as off.
		if v.Mode == 8 {
			v.On = false
		}
		v.Level = map[byte]byte{3: 0x31, 2: 0x32, 1: 0x33, 5: 0x70}[v.Mode]
	} else if s.IsAuto {
		v.Level = 0x70
	} else {
		v.Level = map[int]byte{34: 0x31, 67: 0x32, 100: 0x33}[s.NebulizationEfficiency]
	}
	return v, nil
}

func evaporativeCommand(mode byte) api.Command {
	// Never overwrite a target humidity that the status endpoint cannot report.
	return api.DeviceCommandRequest{CommandType: "command", Command: "setMode", Parameter: fmt.Sprintf(`{"mode":%d}`, mode)}
}

func modeCommand(evaporative bool, level byte) (api.Command, error) {
	if evaporative {
		mode, ok := map[byte]byte{0x31: 3, 0x32: 2, 0x33: 1, 0x70: 5}[level]
		if ok {
			return evaporativeCommand(mode), nil
		}
	} else {
		mode, ok := map[byte]api.HumidifierMode{0x31: api.LowMode, 0x32: api.MidMode, 0x33: api.HighMode, 0x70: api.AutoMode}[level]
		if ok {
			return api.SetModeCommand(mode), nil
		}
	}
	return nil, errors.New("invalid humidifier level")
}

// ErrDifferentState accompanies a valid post-command reading, even if the POST timed out.
var ErrDifferentState = errors.New("SwitchBot reported a different state after the command")
var ErrUnconfirmed = errors.New("SwitchBot change unconfirmed")
var ErrPowerOff = errors.New("turn the humidifier on before changing mode")

func (h *Humidifier) Set(ctx context.Context, epc, value byte) (HumidifierState, error) {
	before, err := h.Read(ctx)
	if err != nil {
		return before, err
	}
	var cmd api.Command
	var matches func(HumidifierState) bool
	switch {
	case epc == 0x80 && (value == 0x30 || value == 0x31):
		cmd = api.TurnOffCommand()
		if value == 0x30 {
			cmd = api.TurnOnCommand()
		}
		matches = func(s HumidifierState) bool { return s.On == (value == 0x30) }
	case epc == 0xf0 && before.evaporative && value >= 1 && value <= 7:
		if !before.On {
			return before, ErrPowerOff
		}
		cmd = evaporativeCommand(value)
		matches = func(s HumidifierState) bool { return s.On && s.Mode == value }
	case epc == 0xc1:
		cmd, err = modeCommand(before.evaporative, value)
		if err != nil {
			return before, err
		}
		if !before.On {
			return before, ErrPowerOff
		}
		matches = func(s HumidifierState) bool { return s.On && s.Level == value }
	default:
		return before, errors.New("unsupported humidifier command")
	}
	if matches(before) {
		return before, nil
	}
	// Reserve time for readback even if the single POST times out.
	post, cancel := context.WithTimeout(ctx, 3*time.Second)
	postErr := h.client.Command(post, h.id, cmd)
	cancel()
	delays := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	// A successful Humidifier2 mode switch can still report the old mode for several seconds.
	if before.evaporative && epc != 0x80 {
		delays = []time.Duration{time.Second, 1500 * time.Millisecond, 2500 * time.Millisecond}
	}
	var last *HumidifierState
readback:
	for _, delay := range delays {
		select {
		case <-ctx.Done():
			break readback
		case <-time.After(delay):
		}
		current, err := h.Read(ctx)
		if err == nil && current.evaporative == before.evaporative {
			if matches(current) {
				return current, nil
			}
			last = &current
		}
	}
	if last != nil {
		return *last, ErrDifferentState
	}
	if ctx.Err() != nil {
		return HumidifierState{}, ctx.Err()
	}
	if postErr != nil {
		return HumidifierState{}, errors.New("SwitchBot command failed; result unconfirmed")
	}
	return HumidifierState{}, ErrUnconfirmed
}

// ValidTarget limits writes to the settings offered by the card.
func ValidTarget(target byte) bool {
	return target >= 40 && target <= 70
}

// SetTarget sends one command. Only BLE can confirm the resulting target.
func (h *Humidifier) SetTarget(ctx context.Context, before HumidifierState, target byte) error {
	mode := before.Mode
	if !before.evaporative || !before.On || (mode != 5 && mode != 6) || !ValidTarget(target) {
		return errors.New("invalid humidifier target")
	}
	cmd := api.DeviceCommandRequest{CommandType: "command", Command: "setMode", Parameter: fmt.Sprintf(`{"mode":%d,"targetHumidify":%d}`, mode, target)}
	if err := h.client.Command(ctx, h.id, cmd); err != nil {
		return errors.New("SwitchBot target humidity command failed")
	}
	return nil
}
