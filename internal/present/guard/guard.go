// Package guard is the L5 panic boundary. Every callback the browser invokes
// runs inside Do, which recovers a panic, counts it and returns its text, so a
// bug rejects one callback's promise instead of ending the page, and tests can
// still see that it happened. It is the only place in the viewer that calls
// recover, and it has no syscall/js dependency so it runs on every platform.
package guard

import (
	"fmt"
	"runtime/debug"
	"sync/atomic"
)

// Guard counts the panics it has recovered. The zero value is ready to use.
type Guard struct {
	panics atomic.Int64
}

// Do runs fn. If fn panics, Do adds one to the counter and returns the panic
// value followed by the goroutine's stack trace; otherwise it returns "".
func (g *Guard) Do(fn func()) (message string) {
	defer func() {
		if r := recover(); r != nil {
			g.panics.Add(1)
			message = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	fn()
	return ""
}

// Panics returns the number of panics Do has recovered.
func (g *Guard) Panics() int64 { return g.panics.Load() }
