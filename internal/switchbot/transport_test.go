package switchbot

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	api "github.com/nasa9084/go-switchbot/v5"
	"github.com/stretchr/testify/require"
)

type fakeCommandTransport func(*http.Request) (*http.Response, error)

func (f fakeCommandTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHumidifierCommandWireFormat(t *testing.T) {
	for _, tc := range []struct {
		cmd      api.Command
		expected string
	}{
		{evaporativeCommand(6), `{"command":"setMode","commandType":"command","parameter":{"mode":6}}`},
		{api.SetModeCommand(api.LowMode), `{"command":"setMode","commandType":"command","parameter":"101"}`},
		{api.TurnOnCommand(), `{"command":"turnOn","commandType":"command","parameter":"default"}`},
	} {
		calls := 0
		rt := fakeCommandTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			defer r.Body.Close()
			require.NotEmpty(t, r.Header.Get("sign"))
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.Equal(t, int64(len(b)), r.ContentLength)
			require.JSONEq(t, tc.expected, string(b))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"statusCode":100}`))}, nil
		})
		client := api.New("test", "test", api.WithHTTPClient(&http.Client{Transport: modeTransport{base: rt}}))
		require.NoError(t, client.Device().Command(t.Context(), "test", tc.cmd))
		require.Equal(t, 1, calls)
	}
}

func TestDelayedEvaporativeModeReadback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		commands := 0
		rt := fakeCommandTransport(func(r *http.Request) (*http.Response, error) {
			response := `{"statusCode":100,"body":{"deviceId":"a","deviceType":"Humidifier2","power":"on","mode":5}}`
			if r.Method == http.MethodPost {
				commands++
				defer r.Body.Close()
				b, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.JSONEq(t, `{"command":"setMode","commandType":"command","parameter":{"mode":6}}`, string(b))
				response = `{"statusCode":100}`
			} else if commands == 1 && time.Since(start) >= 4*time.Second {
				response = strings.Replace(response, `"mode":5`, `"mode":6`, 1)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})
		client := api.New("test", "test", api.WithHTTPClient(&http.Client{Transport: modeTransport{base: rt}}))
		h := Humidifier{id: "a", client: client.Device()}
		state, err := h.Set(t.Context(), 0xf0, 6)
		require.NoError(t, err)
		require.Equal(t, byte(6), state.Mode)
		require.Equal(t, 1, commands)
	})
}
