package serve_test

import (
	"context"
	"testing"
	"time"
)

var fstestEpoch = time.Unix(0, 0)

func contextWithCancel(t testing.TB) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithCancel(t.Context())
}
