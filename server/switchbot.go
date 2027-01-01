package server

import (
	"context"
	"echonet-list/echonet_lite/handler"
	"echonet-list/internal/switchbot"
	"maps"
	"slices"
	"sync"
	"time"
)

const meterTimeout = 2 * time.Minute

func startMeters(parent context.Context, meters switchbot.Meters, data *handler.DataManagementHandler) func() {
	ctx, cancel := context.WithCancel(parent)
	data.RegisterSensors(slices.Collect(maps.Values(meters)))
	samples := make(chan switchbot.Sample)
	var wg sync.WaitGroup
	wg.Go(func() { meters.Watch(ctx, samples) })
	wg.Go(func() {
		timer := time.NewTicker(5 * time.Second)
		defer timer.Stop()
		last := map[byte]time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-samples:
				last[s.Instance] = time.Now()
				data.UpdateSensors(s.Instance, s.Tenths, s.Humidity)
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
