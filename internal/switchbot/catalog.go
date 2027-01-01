package switchbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	api "github.com/nasa9084/go-switchbot/v5"
)

type Meter struct {
	Blind    bool   `json:"blind,omitempty"`
	Hub2     bool   `json:"hub2,omitempty"`
	Instance int    `json:"instance"`
	Name     string `json:"name"`
}

// Catalog keeps assignments even if a device temporarily disappears from List.
type Catalog map[string]Meter

func address(s string) string { return strings.ToUpper(strings.ReplaceAll(s, ":", "")) }

func (c Catalog) Meters() (Meters, error) {
	entries := map[string]int{}
	for id, m := range c {
		entries[id] = m.Instance
	}
	return NewMeters(entries)
}

func LoadCatalog(path string, fixed map[string]int) (Catalog, error) {
	c := Catalog{}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err == nil {
			if json.Unmarshal(raw, &c) != nil || c == nil {
				return nil, errors.New("invalid SwitchBot catalog")
			}
			for id := range c {
				if id != address(id) {
					return nil, errors.New("invalid catalog key")
				}
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if _, err := NewMeters(fixed); err != nil {
		return nil, err
	}
	for id, n := range fixed {
		key := address(id)
		m, ok := c[key]
		if ok && (m.Instance != n || m.Blind) {
			return nil, fmt.Errorf("SwitchBot catalog conflicts with configured instance %d", n)
		}
		m.Instance = n
		c[key] = m
	}
	_, err := c.Meters()
	return c, err
}

func (c Catalog) Save(path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".meters-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(c), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (c Catalog) Merge(devices []api.Device) (Catalog, error) {
	next := maps.Clone(c)
	if next == nil {
		next = Catalog{}
	}
	taken := map[int]bool{}
	for _, m := range next {
		taken[m.Instance] = true
	}
	names := map[string]string{}
	blinds := map[string]bool{}
	hubs := map[string]bool{}
	for _, d := range devices {
		switch d.Type {
		case api.BlindTilt, api.Hub2, api.Meter, api.MeterPlus, api.MeterPlusJP, api.MeterPlusUS, api.WoIOSensor, api.MeterPro, api.MeterProCO2, "Outdoor Meter", "Meter Pro", "Meter Pro CO2":
		default:
			continue
		}
		id := address(d.ID)
		if _, err := NewMeters(map[string]int{id: 1}); err != nil {
			continue
		}
		blinds[id] = d.Type == api.BlindTilt
		hubs[id] = d.Type == api.Hub2
		names[id] = strings.TrimSpace(d.Name)
	}
	for _, id := range slices.Sorted(maps.Keys(names)) {
		m, ok := next[id]
		if ok && m.Blind != blinds[id] {
			return nil, errors.New("SwitchBot catalog device type conflict")
		}
		m.Blind = blinds[id]
		if !ok {
			n := 1
			for taken[n] {
				n++
			}
			if n > 127 {
				return nil, errors.New("no free SwitchBot meter instances")
			}
			m.Instance = n
			taken[n] = true
		}
		if names[id] != "" {
			m.Name = names[id]
		}
		m.Hub2 = hubs[id]
		next[id] = m
	}
	return next, nil
}

// Refresh uses only the account's device list. Do not log API responses or credentials.
func (c Catalog) Refresh(ctx context.Context, credentials string) (Catalog, error) {
	client, err := newClient(credentials)
	if err != nil {
		return nil, err
	}
	devices, _, err := client.Device().List(ctx)
	if err != nil {
		return nil, errors.New("SwitchBot device list request failed")
	}
	return c.Merge(devices)
}

func newClient(credentials string) (*api.Client, error) {
	var auth struct{ OpenToken, SecretKey string }
	if _, err := toml.DecodeFile(credentials, &auth); err != nil || auth.OpenToken == "" || auth.SecretKey == "" {
		return nil, errors.New("SwitchBot credentials unavailable")
	}
	client := api.New(auth.OpenToken, auth.SecretKey, api.WithHTTPClient(&http.Client{Transport: modeTransport{base: http.DefaultTransport}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	return client, nil
}
