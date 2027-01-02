package server

import (
	"cmp"
	"echonet-list/config"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const jmaBase = "https://www.jma.go.jp/bosai/"

var japanTime = time.FixedZone("JST", 9*3600)

type weatherReport struct {
	Name        string    `json:"name"`
	Observed    time.Time `json:"observed"`
	Temperature *float64  `json:"temperature"`
	Humidity    *float64  `json:"humidity"`
	Forecast    string    `json:"forecast"`
}

// JMA pairs each observation with a quality flag. Only 0 denotes normal data.
type reading []*float64

func (r reading) normal() *float64 {
	if len(r) != 2 || r[1] == nil || *r[1] != 0 {
		return nil
	}
	return r[0]
}

type observations map[string]struct{ Temp, Humidity reading }

func (w *weatherReport) observe(rows observations, now time.Time) {
	for stamp, row := range rows {
		at, err := time.ParseInLocation("20060102150405", stamp, japanTime)
		if err != nil || at.After(now) || now.Sub(at) > 30*time.Minute || !at.After(w.Observed) {
			continue
		}
		temp, humidity := row.Temp.normal(), row.Humidity.normal()
		if temp != nil || humidity != nil {
			w.Observed, w.Temperature, w.Humidity = at, temp, humidity
		}
	}
}

type forecasts []struct {
	TimeSeries []struct {
		TimeDefines []time.Time
		Areas       []struct {
			Area     struct{ Code string }
			Weathers []string
		}
	}
}

func (f forecasts) today(area string, now time.Time) string {
	if len(f) == 0 {
		return ""
	}
	for _, series := range f[0].TimeSeries {
		for _, a := range series.Areas {
			if a.Area.Code != area {
				continue
			}
			for i, start := range series.TimeDefines {
				if i < len(a.Weathers) && start.In(japanTime).Format(time.DateOnly) == now.In(japanTime).Format(time.DateOnly) {
					return a.Weathers[i]
				}
			}
		}
	}
	return ""
}

type jmaHTTPError struct {
	path, status string
	code         int
}

func (e *jmaHTTPError) Error() string { return fmt.Sprintf("%s: %s", e.path, e.status) }

func jmaJSON(base, path string, dst any) error {
	client := http.Client{Timeout: 4 * time.Second}
	res, err := client.Get(base + path)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return &jmaHTTPError{path: path, status: res.Status, code: res.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst)
}

func loadWeather(cfg config.WeatherConfig, now time.Time) weatherReport {
	w := weatherReport{Name: cmp.Or(cfg.Name, cfg.Station)}
	w.loadObservations(jmaBase, cfg.Station, now, slog.Default())
	if cfg.Office != "" && cfg.Area != "" {
		var f forecasts
		if err := jmaJSON(jmaBase, "forecast/data/forecast/"+cfg.Office+".json", &f); err != nil {
			slog.Warn("Failed to fetch forecast", "error", err)
		} else {
			w.Forecast = f.today(cfg.Area, now)
		}
	}
	return w
}

func (w *weatherReport) loadObservations(base, station string, now time.Time, logger *slog.Logger) {
	// Point files cover three hours. At a boundary the new file may not exist yet.
	var pending *jmaHTTPError
	block := now.In(japanTime).Truncate(3 * time.Hour)
	for _, at := range []time.Time{block, block.Add(-3 * time.Hour)} {
		if now.Sub(at) >= 3*time.Hour+30*time.Minute {
			break
		}
		var rows observations
		path := "amedas/data/point/" + station + "/" + at.Format("20060102_15") + ".json"
		if err := jmaJSON(base, path, &rows); err != nil {
			if e, ok := err.(*jmaHTTPError); ok && e.code == http.StatusNotFound && at.Equal(block) {
				pending = e
			} else {
				logger.Warn("Failed to fetch observations", "error", err)
			}
			continue
		}
		w.observe(rows, now)
		if !w.Observed.IsZero() {
			if pending != nil {
				logger.Debug("Using previous observations while next file is unavailable", "error", pending)
			}
			return
		}
	}
	if pending != nil {
		logger.Warn("Failed to fetch observations", "error", pending)
	}
}

type weatherCache struct {
	mu         sync.Mutex
	next       time.Time
	refreshing bool
	report     weatherReport
}

func (c *weatherCache) get(now time.Time, load func() weatherReport) weatherReport {
	c.mu.Lock()
	if c.refreshing || now.Before(c.next) {
		defer c.mu.Unlock()
		return c.report
	}
	c.refreshing = true
	c.mu.Unlock()

	fresh := load()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	c.next = now.Add(time.Minute)
	if !fresh.Observed.IsZero() && !fresh.Observed.Before(c.report.Observed) {
		c.report = fresh
		c.next = now.Add(5 * time.Minute)
	}
	return c.report
}

func weatherHandler(cfg config.WeatherConfig) http.HandlerFunc {
	var cache weatherCache
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if cfg.Station == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		now := time.Now().In(japanTime)
		data := cache.get(now, func() weatherReport { return loadWeather(cfg, now) })
		if time.Since(data.Observed) > 30*time.Minute {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(data)
	}
}
