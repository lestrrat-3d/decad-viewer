// Package serve hosts the viewer page for local use. It serves a prepared site
// directory, any number of body files and any number of sample scenes. Cancelling the context passed to Run is the only
// way to stop it. A handler panic propagates to net/http, which logs it and
// closes that connection.
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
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

// Sample is a scene the page offers to open from its empty state.
type Sample struct {
	// Title is the label the page shows for the scene.
	Title string
	// Bodies are the files the scene opens, in order.
	Bodies []Body
}

// Server is a validated configuration. It holds no run state, so one Server
// may be run any number of times.
type Server struct {
	addr        string
	site        fs.FS
	bodies      []Body
	samples     []Sample
	remoteToken *string
	tailscale   remote.Tailscale
	log         *slog.Logger
}

// bodyEntry is one item of /bodies.json and of a sample's bodies.
type bodyEntry struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// sampleEntry is one item of /samples.json.
type sampleEntry struct {
	Title  string      `json:"title"`
	Bodies []bodyEntry `json:"bodies"`
}

// New returns a server for addr that serves the files of site at their paths.
// It serves bodies at /bodies/0, /bodies/1 and so on, and lists them in order
// as JSON at /bodies.json, an array of {name, url}, which is an empty array
// when there are none. It serves body j of sample i at /samples/i/j and lists
// the samples at /samples.json, an array of {title, bodies: [{name, url}]},
// also an empty array when there are none. site must hold index.html.
func New(addr string, site fs.FS, bodies []Body, samples []Sample, opts ...func(*Server)) (*Server, error) {
	if _, err := fs.Stat(site, "index.html"); err != nil {
		return nil, err
	}
	own := make([]Sample, len(samples))
	for i, sm := range samples {
		own[i] = Sample{Title: sm.Title, Bodies: slices.Clone(sm.Bodies)}
	}
	s := &Server{addr: addr, site: site, bodies: slices.Clone(bodies), samples: own, remoteToken: nil, tailscale: remote.Tailscale{Users: nil, Hosts: nil}, log: slog.New(slog.DiscardHandler)}
	for _, opt := range opts {
		opt(s)
	}
	return s, nil
}

// WithRemote enables the control API.
func WithRemote(token string) func(*Server) {
	return func(s *Server) { s.remoteToken = &token }
}

// WithTailscale signs in the requests ts lists to the control API without the
// token. It has an effect only with WithRemote and on a loopback listener.
func WithTailscale(ts remote.Tailscale) func(*Server) {
	return func(s *Server) {
		s.tailscale = remote.Tailscale{Users: slices.Clone(ts.Users), Hosts: slices.Clone(ts.Hosts)}
	}
}

// WithLog sends the control API's log lines to log. Without it they are
// discarded. log must not be nil.
func WithLog(log *slog.Logger) func(*Server) {
	return func(s *Server) { s.log = log }
}

// serveBody serves one body file at path.
func serveBody(mux *http.ServeMux, path string, b Body) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, b.Name, time.Time{}, bytes.NewReader(b.Data))
	})
}

// serveJSON serves v, marshalled once, at path.
func serveJSON(mux *http.ServeMux, path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})
	return nil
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
	var token string
	bound, _ := ln.Addr().(*net.TCPAddr)
	loopback := bound != nil && bound.IP.IsLoopback()
	if !loopback && len(s.bodies) != 0 {
		_ = ln.Close()
		return nil, errors.New("startup body files require a loopback listener")
	}
	if s.remoteToken != nil {
		token = *s.remoteToken
		mux.Handle(remote.Prefix, remote.Handler(ctx, token, loopback, s.tailscale, s.log))
	}
	list := make([]bodyEntry, len(s.bodies))
	for i, b := range s.bodies {
		list[i] = bodyEntry{Name: b.Name, URL: "bodies/" + strconv.Itoa(i)}
		serveBody(mux, "/"+list[i].URL, b)
	}
	localSamples := s.samples
	if !loopback {
		localSamples = nil
	}
	samples := make([]sampleEntry, len(localSamples))
	for i, sm := range localSamples {
		samples[i] = sampleEntry{Title: sm.Title, Bodies: make([]bodyEntry, len(sm.Bodies))}
		for j, b := range sm.Bodies {
			samples[i].Bodies[j] = bodyEntry{Name: b.Name, URL: "samples/" + strconv.Itoa(i) + "/" + strconv.Itoa(j)}
			serveBody(mux, "/"+samples[i].Bodies[j].URL, b)
		}
	}
	if err := errors.Join(serveJSON(mux, "/bodies.json", list), serveJSON(mux, "/samples.json", samples)); err != nil {
		_ = ln.Close()
		return nil, err
	}
	// A request the Tailscale list signs in is told it needs no token.
	enabled := s.remoteToken != nil
	mux.HandleFunc("/remote-config.json", func(w http.ResponseWriter, r *http.Request) {
		required := token != "" && !s.tailscale.SignedIn(r, loopback)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"enabled":%t,"tokenRequired":%t}`, enabled, required)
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
