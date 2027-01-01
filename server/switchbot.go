package server

import (
	"context"
	"echonet-list/echonet_lite"
	"echonet-list/echonet_lite/handler"
	"echonet-list/internal/switchbot"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const meterTimeout = 2 * time.Minute

func startMeters(parent context.Context, meters switchbot.Meters, data *handler.DataManagementHandler) func() {
	data.RegisterSensors(slices.Collect(maps.Values(meters)))
	return runMeters(parent, meters, data, &switchbot.Receiver{})
}

func runMeters(parent context.Context, meters switchbot.Meters, data *handler.DataManagementHandler, r *switchbot.Receiver) func() {
	r.Configure(meters)
	ctx, cancel := context.WithCancel(parent)

	samples := make(chan switchbot.Sample)
	var wg sync.WaitGroup
	wg.Go(func() { r.Watch(ctx, samples) })
	wg.Go(func() {
		timer := time.NewTicker(5 * time.Second)
		defer timer.Stop()
		last := map[byte]time.Time{}
		blinds := map[byte]time.Time{}
		humidifiers := make(humidifierSamples)
		heartbeat := os.Getenv("SWITCHBOT_HEARTBEAT")
		var nextHeartbeat time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-samples:
				if s.MeterBattery != nil {
					data.UpdateMeterBattery(s.Instance, *s.MeterBattery)
					continue
				}
				if v := s.Blind; v != nil {
					blinds[s.Instance] = time.Now()
					data.UpdateBlind(s.Instance, *v)
					continue
				}
				if s.Humidifier != nil {
					humidifiers.update(data, s.Instance, *s.Humidifier, time.Now())
					continue
				}
				last[s.Instance] = time.Now()
				data.UpdateSensors(s.Instance, s.Tenths, s.Humidity)
				// Only successful BLE samples advance the optional monitoring file.
				if heartbeat != "" && last[s.Instance].After(nextHeartbeat) {
					nextHeartbeat = last[s.Instance].Add(time.Minute)
					if err := os.WriteFile(heartbeat, []byte("ok\n"), 0600); err != nil {
						slog.Warn("Failed to update SwitchBot heartbeat", "err", err)
					}
				}
			case now := <-timer.C:
				expireMeters(data, last, now)
				for n, t := range blinds {
					if now.Sub(t) >= meterTimeout {
						data.ExpireBlind(n)
						delete(blinds, n)
					}
				}
				humidifiers.expire(data, now)
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}

func expireMeters(data *handler.DataManagementHandler, last map[byte]time.Time, now time.Time) {
	for instance, at := range last {
		if now.Sub(at) >= meterTimeout {
			data.ExpireSensors(instance)
			delete(last, instance)
		}
	}
}

// Compare normalized BlueZ paths, not instance numbers shared across classes.
func validateMeterAddresses(c switchbot.Catalog, humidifiers switchbot.Meters) error {
	meters, err := c.Meters()
	if err != nil {
		return err
	}
	for path, n := range meters {
		if _, ok := humidifiers[path]; ok {
			return fmt.Errorf("SwitchBot meter instance %d also configured as a humidifier", n)
		}
	}
	return nil
}

const catalogFile = "switchbot-meters.json"

func startCatalog(parent context.Context, catalog switchbot.Catalog, syncNames bool, humidifierBLE switchbot.Meters, data *handler.DataManagementHandler) func() {
	ctx, cancel := context.WithCancel(parent)
	meters, _ := catalog.Meters()
	r := &switchbot.Receiver{Humidifiers: humidifierBLE}
	configure := func(c switchbot.Catalog) {
		names := map[byte]handler.MeterInfo{}
		blinds := map[byte]bool{}
		var sensors []byte
		for _, m := range c {
			n := byte(m.Instance)
			names[n] = handler.MeterInfo{Name: m.Name, Hub2: m.Hub2}
			if m.Blind {
				blinds[n] = true
			} else {
				sensors = append(sensors, n)
			}
		}
		if len(c) > 0 {
			data.RegisterCatalog(sensors, slices.Collect(maps.Keys(blinds)))
		}
		data.SetMeterInfo(names)
		r.ConfigureBlinds(blinds)
	}
	configure(catalog)
	stop := runMeters(ctx, meters, data, r)
	if !syncNames {
		return func() { cancel(); stop() }
	}
	done := make(chan struct{})
	go func() {
		defer close(done)

		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			dir := os.Getenv("CREDENTIALS_DIRECTORY")
			if dir == "" {
				slog.Warn("SwitchBot sync requires a systemd credential")
				return
			}
			next, err := catalog.Refresh(ctx, filepath.Join(dir, "switchbot.toml"))
			if ctx.Err() != nil {
				return
			}
			if err == nil && !maps.Equal(next, catalog) {
				if err = validateMeterAddresses(next, humidifierBLE); err == nil {
					err = next.Save(catalogFile)
				}
				if err == nil {
					configure(next)
					meters, _ := next.Meters()
					r.Configure(meters)
					catalog = next
					slog.Info("SwitchBot catalog updated", "meters", len(catalog))
				}
			}
			if err != nil {
				slog.Warn("SwitchBot sync failed; retaining previous catalog", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done; stop() }
}

func configuredHumidifiers(entries map[string]switchbot.HumidifierConfig) (map[byte]handler.Humidifier, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		return nil, errors.New("SwitchBot humidifiers require a systemd credential")
	}
	devices, err := switchbot.NewHumidifiers(filepath.Join(dir, "switchbot.toml"), entries)
	if err != nil {
		return nil, err
	}
	result := map[byte]handler.Humidifier{}
	for _, c := range entries {
		loc := echonet_lite.InstallationLocationAliases()[c.Location]
		if len(loc) != 1 || strings.TrimSpace(c.Name) == "" {
			return nil, errors.New("invalid SwitchBot humidifier name or location")
		}
		result[byte(c.Instance)] = handler.Humidifier{Name: c.Name, Location: loc, Power: devices[c.Instance]}
	}
	return result, nil
}

type humidifierSample struct {
	reading switchbot.HumidifierReading
	at      time.Time
}
type humidifierSamples map[byte]humidifierSample

func (samples humidifierSamples) update(data *handler.DataManagementHandler, n byte, v switchbot.HumidifierReading, now time.Time) {
	if old, ok := samples[n]; !ok || old.reading != v {
		data.UpdateHumidifierBLE(n, &v)
	}
	samples[n] = humidifierSample{v, now}
}

func (samples humidifierSamples) expire(data *handler.DataManagementHandler, now time.Time) {
	for n, s := range samples {
		if now.Sub(s.at) >= meterTimeout {
			data.UpdateHumidifierBLE(n, nil)
			delete(samples, n)
		}
	}
}
