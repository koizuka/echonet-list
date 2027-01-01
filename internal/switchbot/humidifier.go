package switchbot

import (
	"context"
	"encoding/hex"
	"errors"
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

func (h *Humidifier) Read(ctx context.Context) (bool, error) {
	s, err := h.client.Status(ctx, h.id)
	if err != nil || !strings.EqualFold(s.ID, h.id) || (s.Type != api.Humidifier && s.Type != api.EvaporativeHumidifier) || s.OnlineStatus == api.CleanerOffline {
		return false, errors.New("SwitchBot humidifier status unavailable")
	}
	switch strings.ToLower(string(s.Power)) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, errors.New("unknown SwitchBot power state")
}

// Set never retries the command: even a timed out POST may have reached the device.
func (h *Humidifier) Set(ctx context.Context, on bool) error {
	current, err := h.Read(ctx)
	if err != nil || current == on {
		return err
	}
	cmd := api.TurnOffCommand()
	if on {
		cmd = api.TurnOnCommand()
	}
	if err := h.client.Command(ctx, h.id, cmd); err != nil {
		return errors.New("SwitchBot command failed; power unconfirmed")
	}
	for _, delay := range []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second} {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		current, err = h.Read(ctx)
		if err == nil && current == on {
			return nil
		}
	}
	return errors.New("SwitchBot power change unconfirmed")
}
