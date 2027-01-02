package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"echonet-list/config"
)

func TestWeatherObservation(t *testing.T) {
	var rows observations
	err := json.Unmarshal([]byte(`{
 "20260102001000":{"temp":[0,0],"humidity":[100,0]},
 "20260102002000":{"temp":[null,0],"humidity":[50,1]},
 "20260102003000":{"temp":[20,0]}
 }`), &rows)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 0, 22, 0, 0, japanTime)
	var w weatherReport
	w.observe(rows, now)
	if !w.Observed.Equal(time.Date(2026, 1, 2, 0, 10, 0, 0, japanTime)) || *w.Temperature != 0 || *w.Humidity != 100 {
		t.Fatalf("%+v", w)
	}
	var stale weatherReport
	stale.observe(rows, now.Add(time.Hour))
	if !stale.Observed.IsZero() {
		t.Fatal("accepted stale data")
	}
}

func TestForecastDateAndArea(t *testing.T) {
	var f forecasts
	err := json.Unmarshal([]byte(`[{"timeSeries":[{"timeDefines":["2026-01-01T17:00:00+09:00","2026-01-02T00:00:00+09:00"],"areas":[{"area":{"code":"a"},"weathers":["雨","雪"]},{"area":{"code":"b"},"weathers":["晴","くもり"]}]}]}]`), &f)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 16, 0, 0, 0, time.UTC)
	if f.today("b", now) != "くもり" || f.today("a", now.Add(24*time.Hour)) != "" {
		t.Fatal("incorrect forecast")
	}
}

func TestWeatherDisabled(t *testing.T) {
	w := httptest.NewRecorder()
	weatherHandler(config.WeatherConfig{})(w, httptest.NewRequest("GET", "/api/weather", nil))
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
}

func TestWeatherCacheDuringFailedRefresh(t *testing.T) {
	now := time.Now()
	var cache weatherCache
	old := weatherReport{Observed: now}
	cache.get(now, func() weatherReport { return old })
	at := now.Add(5 * time.Minute)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan weatherReport, 1)
	go func() {
		done <- cache.get(at, func() weatherReport {
			close(started)
			<-release
			return weatherReport{}
		})
	}()
	<-started
	read := make(chan weatherReport, 1)
	go func() {
		read <- cache.get(at, func() weatherReport { t.Error("duplicate refresh"); return weatherReport{} })
	}()
	select {
	case got := <-read:
		if got != old {
			t.Error("missing cached observation")
		}
	case <-time.After(time.Second):
		t.Error("reader blocked on refresh")
	}
	close(release)
	if <-done != old {
		t.Error("failed refresh discarded observation")
	}
	retry := at.Add(time.Minute)
	if got := cache.get(retry, func() weatherReport { return weatherReport{Observed: retry} }); got.Observed != retry {
		t.Error("missing retry")
	}
}

func TestObservationFileRollover(t *testing.T) {
	const valid = `{"20270102235000":{"temp":[1,0]}}`
	for _, tc := range []struct {
		name               string
		status             int
		previous           string
		minute             int
		wantData, wantWarn bool
	}{
		{"midnight fallback", 404, valid, 4, true, false},
		{"stale previous", 404, valid, 21, false, true},
		{"invalid quality", 404, `{"20270102235000":{"temp":[1,1]}}`, 4, false, true},
		{"both missing", 404, "", 4, false, true},
		{"server error", 503, valid, 4, true, true},
		{"outside fallback", 404, valid, 35, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/amedas/data/point/43256/20270103_00.json":
					w.WriteHeader(tc.status)
				case "/amedas/data/point/43256/20270102_21.json":
					if tc.previous == "" {
						http.NotFound(w, r)
						return
					}
					_, _ = w.Write([]byte(tc.previous))
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer server.Close()
			var out bytes.Buffer
			var report weatherReport
			report.loadObservations(server.URL+"/", "43256", time.Date(2027, 1, 3, 0, tc.minute, 0, 0, japanTime), slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
			if (report.Temperature != nil) != tc.wantData || strings.Contains(out.String(), "level=WARN") != tc.wantWarn || strings.Contains(out.String(), "level=DEBUG") == tc.wantWarn {
				t.Fatalf("unexpected report %+v, log %s", report, out.String())
			}
		})
	}
}
