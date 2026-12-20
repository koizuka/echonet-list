package server

import (
	"encoding/json"
	"net/http/httptest"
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
	if w.Observed.Minute() != 10 || *w.Temperature != 0 || *w.Humidity != 100 {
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
