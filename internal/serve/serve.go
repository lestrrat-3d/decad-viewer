// Package serve hosts the viewer page for local use. It serves a prepared site
// directory and one body file. Cancelling the context passed to Run is the only
// way to stop it. A handler panic propagates to net/http, which logs it and
// closes that connection.
package serve

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// ErrServerClosed is the terminal error of a server stopped by its context.
var ErrServerClosed = errors.New("serve: server closed")

const shutdownTimeout = 5 * time.Second

// Server is a validated configuration. It holds no run state, so one Server
// may be run any number of times.
type Server struct {
	addr string
	site fs.FS
	body []byte
}

// New returns a server for addr that serves the files of site at their paths
// and body at /body.dcs. site must hold index.html. An empty body serves no
// /body.dcs.
func New(addr string, site fs.FS, body []byte) (*Server, error) {
	if _, err := fs.Stat(site, "index.html"); err != nil {
		return nil, err
	}
	return &Server{addr: addr, site: site, body: body}, nil
}

// Controller is the handle to a running server.
type Controller struct {
	done chan struct{}
	err  atomic.Pointer[error]
	addr net.Addr
}

// Done is closed when the server has fully stopped.
func (c *Controller) Done() <-chan struct{} { return c.done }

// Err returns why the server stopped: ErrServerClosed after its context was
// cancelled, or the failure. It is nil while the server runs.
func (c *Controller) Err() error {
	if p := c.err.Load(); p != nil {
		return *p
	}
	return nil
}

// Wait blocks until the server stops and returns Err.
func (c *Controller) Wait() error {
	<-c.done
	return c.Err()
}

// Addr returns the address the server listens on.
func (c *Controller) Addr() net.Addr { return c.addr }

// Run binds the address and serves until ctx is cancelled. It returns once the
// listener is bound; bind errors are returned, later errors are on the
// controller.
func (s *Server) Run(ctx context.Context) (*Controller, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(s.site))
	if len(s.body) > 0 {
		mux.HandleFunc("/body.dcs", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "body.dcs", time.Time{}, bytes.NewReader(s.body))
		})
	}
	srv := new(http.Server)
	srv.Handler = mux
	srv.ReadHeaderTimeout = 10 * time.Second

	ctrl := new(Controller)
	ctrl.done = make(chan struct{})
	ctrl.addr = ln.Addr()
	go func() {
		defer close(ctrl.done)
		serveErr := make(chan error, 1)
		go func() { serveErr <- srv.Serve(ln) }()

		select {
		case err := <-serveErr:
			ctrl.err.Store(&err)
		case <-ctx.Done():
			// The run context is already cancelled; shutdown gets its own bound.
			shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
			defer cancel()
			err := srv.Shutdown(shutCtx)
			serr := <-serveErr
			switch {
			case err != nil:
			case serr != nil && !errors.Is(serr, http.ErrServerClosed):
				err = serr
			default:
				err = ErrServerClosed
			}
			ctrl.err.Store(&err)
		}
	}()
	return ctrl, nil
}
