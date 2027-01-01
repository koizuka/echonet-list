package switchbot

import (
	"context"
	"errors"
	api "github.com/nasa9084/go-switchbot/v5"
)

// Blind binds cloud commands to an explicitly allowed physical device.
type Blind struct {
	id     string
	client deviceAPI
}

func (c Catalog) Controls(credentials string, ids []string) (map[byte]*Blind, error) {
	client, err := newClient(credentials)
	if err != nil {
		return nil, err
	}
	controls := map[byte]*Blind{}
	for _, raw := range ids {
		id := address(raw)
		m := c[id]
		if !m.Blind || controls[byte(m.Instance)] != nil {
			return nil, errors.New("unknown or duplicate SwitchBot blind; sync before enabling control")
		}
		controls[byte(m.Instance)] = &Blind{id: id, client: client.Device()}
	}
	return controls, nil
}

// SetPosition converts the BLE scale to the cloud direction and opening percentage.
func (b *Blind) SetPosition(ctx context.Context, p byte) error {
	if p > 100 {
		return errors.New("invalid blind position")
	}
	cmd := api.BlindTiltSetPositionCommand(api.DownDirection, int(p)*2)
	if p > 50 {
		cmd = api.BlindTiltSetPositionCommand(api.UpDirection, (100-int(p))*2)
	}
	if err := b.client.Command(ctx, b.id, cmd); err != nil {
		return errors.New("SwitchBot blind command failed")
	}
	return nil
}
