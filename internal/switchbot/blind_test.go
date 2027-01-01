package switchbot

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBlindPosition(t *testing.T) {
	c := &fakeCloud{}
	b := Blind{client: c}
	for p, want := range map[byte]string{0: "down;0", 35: "down;70", 36: "down;72", 50: "down;100", 64: "up;72", 100: "up;0"} {
		require.NoError(t, b.SetPosition(t.Context(), p))
		cmd := c.commands[len(c.commands)-1]
		require.Equal(t, "setPosition", cmd.Command)
		require.Equal(t, want, cmd.Parameter)
	}
	require.Error(t, b.SetPosition(t.Context(), 101))
	require.Len(t, c.commands, 6)
}
