package server

import (
	"context"
	"echonet-list/echonet_lite/handler"
	"echonet-list/internal/switchbot"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const meterTimeout = 2 * time.Minute

func startMeters(parent context.Context, meters switchbot.Meters, data *handler.DataManagementHandler) func() {
	return runMeters(parent, meters, data, &switchbot.Receiver{})
}

func runMeters(parent context.Context, meters switchbot.Meters, data *handler.DataManagementHandler, r *switchbot.Receiver) func() {
	r.Configure(meters)
	ctx, cancel := context.WithCancel(parent)
	if len(meters) > 0 {
		data.RegisterSensors(slices.Collect(maps.Values(meters)))
	}
	samples := make(chan switchbot.Sample)
	var wg sync.WaitGroup
	wg.Go(func() { r.Watch(ctx, samples) })
	wg.Go(func() {
		timer := time.NewTicker(5 * time.Second)
		defer timer.Stop()
		last := map[byte]time.Time{}
		heartbeat := os.Getenv("SWITCHBOT_HEARTBEAT")
		var nextHeartbeat time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-samples:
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

const catalogFile = "switchbot-meters.json"

func startCatalog(parent context.Context, catalog switchbot.Catalog, syncNames bool, data *handler.DataManagementHandler) func() {
	ctx, cancel := context.WithCancel(parent)
	meters, _ := catalog.Meters()
	r := &switchbot.Receiver{}
	stop := runMeters(ctx, meters, data, r)
	if !syncNames {
		return func() { cancel(); stop() }
	}
	applyNames := func(c switchbot.Catalog) {
		names := make(map[byte]string, len(c))
		for _, m := range c {
			names[byte(m.Instance)] = m.Name
		}
		data.SetMeterNames(names)
	}
	applyNames(catalog)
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
				if err = next.Save(catalogFile); err == nil {
					if len(next) != len(catalog) {
						meters, _ := next.Meters()
						data.RegisterSensors(slices.Collect(maps.Values(meters)))
						r.Configure(meters)
					}
					applyNames(next)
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
