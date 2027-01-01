package switchbot

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	api "github.com/nasa9084/go-switchbot/v5"
)

// go-switchbot v5.3.0 models parameter as a string. Humidifier2 accepts a
// stringified setMode object but silently ignores it. Keep SDK authentication
// and response handling, changing only this command's wire representation.
type modeTransport struct{ base http.RoundTripper }

func (t modeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/commands") || req.GetBody == nil {
		return t.base.RoundTrip(req)
	}
	copyBody, err := req.GetBody()
	if err != nil {
		req.Body.Close()
		return nil, err
	}
	var cmd api.DeviceCommandRequest
	err = json.NewDecoder(copyBody).Decode(&cmd)
	copyBody.Close()
	if err != nil || cmd.CommandType != "command" || cmd.Command != "setMode" || !strings.HasPrefix(cmd.Parameter, "{") {
		return t.base.RoundTrip(req)
	}
	req.Body.Close()
	payload, err := json.Marshal(struct {
		Command     string          `json:"command"`
		CommandType string          `json:"commandType"`
		Parameter   json.RawMessage `json:"parameter"`
	}{cmd.Command, cmd.CommandType, json.RawMessage(cmd.Parameter)})
	if err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.Body = io.NopCloser(bytes.NewReader(payload))
	out.ContentLength = int64(len(payload))
	out.GetBody = nil
	return t.base.RoundTrip(out)
}
