// Package serve hosts the viewer page for local use. It serves a prepared site
// directory and any number of body files. Cancelling the context passed to Run is the only
// way to stop it. A handler panic propagates to net/http, which logs it and
// closes that connection.
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

// ErrServerClosed is the terminal error of a server stopped by its context.
var ErrServerClosed = errors.New("serve: server closed")

const shutdownTimeout = 5 * time.Second

// Body is a body file the page opens when it starts.
type Body struct {
	// Name is the label and file name the page shows.
	Name string
	// Data is the file content: binary frames or a STEP file.
	Data []byte
}

// Server is a validated configuration. It holds no run state, so one Server
// may be run any number of times.
type Server struct {
	addr   string
	site   fs.FS
	bodies []Body
}

// bodyEntry is one item of /bodies.json.
type bodyEntry struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// New returns a server for addr that serves the files of site at their paths.
// It serves bodies at /bodies/0, /bodies/1 and so on, and lists them in order
// as JSON at /bodies.json, an array of {name, url}, which is an empty array
// when there are none. site must hold index.html.
func New(addr string, site fs.FS, bodies []Body) (*Server, error) {
	if _, err := fs.Stat(site, "index.html"); err != nil {
		return nil, err
	}
	return &Server{addr: addr, site: site, bodies: slices.Clone(bodies)}, nil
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
	list := make([]bodyEntry, len(s.bodies))
	for i, b := range s.bodies {
		list[i] = bodyEntry{Name: b.Name, URL: "bodies/" + strconv.Itoa(i)}
		mux.HandleFunc("/bodies/"+strconv.Itoa(i), func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, b.Name, time.Time{}, bytes.NewReader(b.Data))
		})
	}
	listJSON, err := json.Marshal(list)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	mux.HandleFunc("/bodies.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(listJSON)
	})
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
