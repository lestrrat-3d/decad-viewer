package guard_test

import (
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/present/guard"
	"github.com/stretchr/testify/require"
)

// TestDoCountsPanics catches a panic that escapes the callback boundary or is
// swallowed without trace: each panic adds one to the counter, the message
// carries the panic value, and a callback that returns normally adds nothing.
func TestDoCountsPanics(t *testing.T) {
	var g guard.Guard

	ran := false
	require.Empty(t, g.Do(func() { ran = true }))
	require.True(t, ran)
	require.Zero(t, g.Panics())

	msg := g.Do(func() { panic("boom") })
	require.Contains(t, msg, "panic: boom")
	require.Contains(t, msg, "guard_test.go")
	require.Equal(t, int64(1), g.Panics())

	var nilMap map[string]int
	msg = g.Do(func() { nilMap["x"] = 1 })
	require.True(t, strings.HasPrefix(msg, "panic: "))
	require.Equal(t, int64(2), g.Panics())

	// A later callback still runs: the page stays alive after a bug.
	ran = false
	require.Empty(t, g.Do(func() { ran = true }))
	require.True(t, ran)
}
