package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	leaseTime   = 2 * time.Minute
	maxReceipts = 2048
	// reportWindow and maxReports bound how many page reports reach the log.
	reportWindow = time.Minute
	maxReports   = 60
	// maxReportBytes bounds one page report's request body.
	maxReportBytes = 8 << 10
)

type reply struct {
	code int
	body []byte
	png  bool
}

type call struct {
	id         string
	op, header string
	body       []byte
	size       int
	hash       [32]byte
	sent       bool
	admitted   time.Time
	done       chan struct{}
	reply      reply
}

type receipt struct {
	hash  [32]byte
	reply reply
}

type broker struct {
	mu, reading, resultReading sync.Mutex
	lease                      string
	generation                 string
	connected                  time.Time
	until                      time.Time
	nextHeavy                  time.Time
	state                      *State
	pending                    *call
	receipts                   map[string]receipt
	wake                       chan struct{}
	streams                    int
	log                        *slog.Logger
	token                      string
	reportsFrom                time.Time
	reports, dropped           int
}

// Tailscale lists who tailscale serve's identity header signs in without the
// token. Both lists must match; empty lists sign in no one.
type Tailscale struct {
	// Users are the Tailscale logins, such as alice@example.com.
	Users []string
	// Hosts are the names tailscale serve sends as Host, such as box.example.ts.net.
	Hosts []string
}

// SignedIn reports whether tailscale serve proxied r for a listed login to a
// listed host. Serve replaces any Tailscale-User-Login header the browser sent
// and connects from loopback, so the header is trusted only on a loopback
// listener and from a loopback peer.
func (ts Tailscale) SignedIn(r *http.Request, loopback bool) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if !loopback || err != nil || !peer.Addr().Unmap().IsLoopback() {
		return false
	}
	return slices.Contains(ts.Users, r.Header.Get("Tailscale-User-Login")) &&
		slices.ContainsFunc(ts.Hosts, func(h string) bool { return strings.EqualFold(h, r.Host) })
}

// Handler creates one broker for the lifetime of a server run. A request that
// ts signs in needs no token and may use a listed host on a loopback listener.
// It logs renderer connections and disconnections with their reason, each
// command's size, status and duration, and the reports the page sends to POST
// tab/log. Log lines never carry the token or the renderer lease. log must not
// be nil.
func Handler(ctx context.Context, token string, loopback bool, ts Tailscale, log *slog.Logger) http.Handler {
	b := new(broker)
	b.wake = make(chan struct{})
	b.receipts = make(map[string]receipt)
	b.log, b.token = log, token
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Prefix+"command", func(w http.ResponseWriter, r *http.Request) { b.command(ctx, w, r) })
	mux.HandleFunc("GET "+Prefix+"state", b.snapshot)
	mux.HandleFunc("GET "+Prefix+"events", func(w http.ResponseWriter, r *http.Request) { b.events(ctx, w, r) })
	mux.HandleFunc("POST "+Prefix+"tab", b.setState)
	mux.HandleFunc("PUT "+Prefix+"tab", b.setState)
	mux.HandleFunc("DELETE "+Prefix+"tab", b.release)
	mux.HandleFunc("GET "+Prefix+"tab/next", func(w http.ResponseWriter, r *http.Request) { b.next(ctx, w, r) })
	mux.HandleFunc("PUT "+Prefix+"tab/result", b.complete)
	mux.HandleFunc("POST "+Prefix+"tab/log", b.report)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		signed := ts.SignedIn(r, loopback)
		if !allowedOrigin(r, loopback && !signed) {
			problem(w, http.StatusForbidden, "invalid viewer host or origin")
			return
		}
		// Without a token every route, tab/log included, is open. The server runs that way only on
		// a loopback address or with the explicit -remote-no-token flag, which already gives anyone
		// who reaches it full control, so unauthenticated report logging opens nothing more.
		if token != "" && !signed && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			problem(w, http.StatusUnauthorized, "viewer token required")
			return
		}
		c := http.NewResponseController(w)
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		_ = c.SetWriteDeadline(time.Now().Add(110 * time.Second))
		defer func() { _ = c.SetReadDeadline(time.Time{}); _ = c.SetWriteDeadline(time.Time{}) }()
		mux.ServeHTTP(w, r)
	})
}

// allowedOrigin accepts the request's own origin, or none. With localHost it
// also requires a loopback Host, against DNS rebinding.
func allowedOrigin(r *http.Request, localHost bool) bool {
	if localHost {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = strings.Trim(r.Host, "[]")
		}
		if !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
			return false
		}
	}
	origin := r.Header.Get("Origin")
	return origin == "" || strings.EqualFold(origin, "https://"+r.Host) ||
		r.TLS == nil && strings.EqualFold(origin, "http://"+r.Host)
}

func jsonReply[T any](code int, value T) reply {
	data, err := json.Marshal(value)
	if err != nil {
		return reply{code: http.StatusInternalServerError, body: []byte(`{"error":"cannot encode viewer response"}`), png: false}
	}
	return reply{code: code, body: data, png: false}
}

func (r reply) write(w http.ResponseWriter) {
	kind := "application/json"
	if r.png {
		kind = "image/png"
	}
	w.Header().Set("Content-Type", kind)
	w.WriteHeader(r.code)
	_, _ = w.Write(r.body)
}

func trouble(code int, msg string) reply                  { return jsonReply(code, map[string]string{"error": msg}) }
func problem(w http.ResponseWriter, code int, msg string) { trouble(code, msg).write(w) }

func readError(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		problem(w, http.StatusRequestEntityTooLarge, "request is too large")
	} else {
		problem(w, http.StatusBadRequest, err.Error())
	}
	return true
}

func (b *broker) command(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if !b.reading.TryLock() {
		problem(w, http.StatusConflict, "viewer is busy")
		return
	}
	c, cached := b.admit(w, r)
	b.reading.Unlock()
	if cached != nil {
		cached.write(w)
		return
	}
	if c == nil {
		return
	}
	timer := time.NewTimer(75 * time.Second)
	defer timer.Stop()
	select {
	case <-c.done:
		c.reply.write(w)
	case <-r.Context().Done():
		b.log.Warn("controller went away before the command finished", "op", c.op, "after", since(c.admitted))
	case <-ctx.Done():
	case <-timer.C:
		b.log.Warn("command timed out", "op", c.op, "after", since(c.admitted), "delivered", b.delivered(c))
		problem(w, http.StatusGatewayTimeout, "renderer did not reply; command outcome unknown")
	}
}

// delivered reports whether the renderer has taken c.
func (b *broker) delivered(c *call) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return c.sent
}

// since rounds the time since t to milliseconds for the log.
func since(t time.Time) time.Duration { return time.Since(t).Round(time.Millisecond) }

func (b *broker) admit(w http.ResponseWriter, r *http.Request) (*call, *reply) {
	id := r.Header.Get(KeyHeader)
	generation, stamp, _ := strings.Cut(id, ".")
	now := time.Now()
	if !freshID(stamp, now) {
		problem(w, http.StatusBadRequest, "expected a fresh Idempotency-Key")
		return nil, nil
	}
	b.mu.Lock()
	b.expire(now)
	current := b.lease != "" && generation == b.generation
	load := r.Header.Get("Content-Type") == "application/octet-stream"
	busy, limited := b.pending != nil, load && now.Before(b.nextHeavy)
	if current && load && !busy && !limited {
		b.nextHeavy = now.Add(time.Second)
	}
	b.mu.Unlock()
	switch {
	case !current || busy:
		problem(w, http.StatusConflict, "viewer is busy or renderer generation is stale")
		return nil, nil
	case limited:
		problem(w, http.StatusTooManyRequests, "wait before uploading")
		return nil, nil
	}
	c := new(call)
	c.id, c.done = id, make(chan struct{})
	var cmd Command
	var err error
	if load {
		query := r.URL.Query()
		name := query.Get("name")
		if name == "" || len(name) > 200 || strings.ContainsAny(name, "/\\\r\n") {
			problem(w, http.StatusBadRequest, "expected a display name without path separators")
			return nil, nil
		}
		appendMode := query.Get("append")
		if appendMode != "" && appendMode != "true" && appendMode != "false" {
			problem(w, http.StatusBadRequest, "append must be true or false")
			return nil, nil
		}
		var args []byte
		args, err = json.Marshal(LoadArgs{Name: name, Append: appendMode == "true"})
		if readError(w, err) {
			return nil, nil
		}
		cmd = Command{Op: "body.load", Args: args}
		c.body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, MaxAssetBytes))
		if err == nil && len(c.body) == 0 {
			err = errors.New("empty body upload")
		}
	} else {
		cmd, err = Parse(http.MaxBytesReader(w, r.Body, MaxCommandBytes))
	}
	if readError(w, err) {
		return nil, nil
	}
	meta, err := json.Marshal(cmd)
	if readError(w, err) {
		return nil, nil
	}
	c.op, c.header = cmd.Op, url.QueryEscape(string(meta))
	digest := sha256.Sum256(c.body)
	c.hash = sha256.Sum256(append(meta, digest[:]...))
	b.mu.Lock()
	now = time.Now()
	if !freshID(stamp, now) {
		b.mu.Unlock()
		problem(w, http.StatusBadRequest, "expected a fresh Idempotency-Key")
		return nil, nil
	}
	b.expire(now)
	if b.lease == "" || generation != b.generation {
		b.mu.Unlock()
		problem(w, http.StatusConflict, "renderer generation is stale")
		return nil, nil
	}
	if previous, ok := b.receipts[id]; ok {
		b.mu.Unlock()
		if previous.hash != c.hash {
			problem(w, http.StatusConflict, "request ID already used for a different command")
			return nil, nil
		}
		return nil, &previous.reply
	}
	if len(b.receipts) >= maxReceipts || c.op == "screenshot.capture" && now.Before(b.nextHeavy) {
		b.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "command capacity reached; try again later")
		return nil, nil
	}
	if c.op == "screenshot.capture" {
		b.nextHeavy = now.Add(time.Second)
	}
	c.size, c.admitted = len(c.body), now
	b.pending = c
	b.publish()
	b.mu.Unlock()
	b.log.Info("command admitted", "op", c.op, "bytes", c.size)
	return c, nil
}

func (b *broker) expire(now time.Time) {
	if b.lease != "" && now.After(b.until) {
		b.disconnect("lease expired: the renderer did not poll for " + leaseTime.String())
	}
	for id := range b.receipts {
		_, stamp, _ := strings.Cut(id, ".")
		if !freshID(stamp, now) {
			delete(b.receipts, id)
		}
	}
}

func (b *broker) disconnect(reason string) {
	attrs := []any{"reason", reason, "generation", short(b.generation), "connectedFor", since(b.connected)}
	if b.pending != nil {
		attrs = append(attrs, "pendingOp", b.pending.op, "pendingDelivered", b.pending.sent)
	}
	b.log.Warn("renderer disconnected", attrs...)
	b.lease = ""
	if b.pending != nil {
		b.finish(trouble(http.StatusConflict, "renderer disconnected; command outcome unknown"))
	}
	b.publish()
}

func (b *broker) finish(answer reply) {
	c := b.pending
	b.pending = nil
	b.log.Info("command finished", "op", c.op, "bytes", c.size, "status", answer.code, "took", since(c.admitted))
	c.reply = answer
	if answer.png {
		answer = trouble(http.StatusConflict, "screenshot already captured; use a new request ID")
	}
	b.receipts[c.id] = receipt{hash: c.hash, reply: answer}
	close(c.done)
	b.publish()
}

func (b *broker) tab(r *http.Request) bool {
	b.expire(time.Now())
	return b.lease != "" && subtle.ConstantTimeCompare([]byte(b.lease), []byte(r.Header.Get(TabHeader))) == 1
}

func (b *broker) setState(w http.ResponseWriter, r *http.Request) {
	var state State
	if readError(w, Decode(http.MaxBytesReader(w, r.Body, MaxCommandBytes), &state)) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Method == http.MethodPut {
		if !b.tab(r) {
			problem(w, http.StatusConflict, "renderer lease expired")
			return
		}
		b.state = &state
		b.publish()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b.expire(time.Now())
	if b.lease != "" {
		problem(w, http.StatusConflict, "another viewer tab is connected")
		return
	}
	b.lease, b.until = rand.Text(), time.Now().Add(leaseTime)
	b.generation, b.connected = rand.Text(), time.Now()
	clear(b.receipts)
	b.state = &state
	b.publish()
	b.log.Info("renderer connected", "generation", short(b.generation), "userAgent", b.clean(r.UserAgent(), 160))
	jsonReply(http.StatusOK, map[string]string{"lease": b.lease}).write(w)
}

func (b *broker) release(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tab(r) {
		b.disconnect("the tab released the lease")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *broker) next(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		b.mu.Lock()
		if !b.tab(r) {
			b.mu.Unlock()
			problem(w, http.StatusConflict, "renderer lease expired")
			return
		}
		b.until = time.Now().Add(leaseTime)
		if c := b.pending; c != nil && !c.sent {
			c.sent = true
			payload := c.body
			c.body = nil
			b.mu.Unlock()
			b.log.Info("command delivered", "op", c.op, "bytes", c.size, "waited", since(c.admitted))
			w.Header().Set("X-Viewer-Command", c.header)
			w.Header().Set(KeyHeader, c.id)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
			return
		}
		wake := b.wake
		b.mu.Unlock()
		select {
		case <-r.Context().Done():
			return
		case <-ctx.Done():
			return
		case <-timer.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-wake:
		}
	}
}

func (b *broker) resultCall(r *http.Request) *call {
	if b.tab(r) && b.pending != nil && b.pending.sent && b.pending.id == r.Header.Get(KeyHeader) {
		return b.pending
	}
	return nil
}

func (b *broker) complete(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	c := b.resultCall(r)
	reserved := c != nil && b.resultReading.TryLock()
	b.mu.Unlock()
	if !reserved {
		problem(w, http.StatusConflict, "no pending result or another result is being read")
		return
	}
	defer b.resultReading.Unlock()
	answer := reply{code: http.StatusOK, body: nil, png: r.Header.Get("Content-Type") == "image/png"}
	var meta struct {
		State *State `json:"state"`
		Error string `json:"error"`
	}
	var err error
	if answer.png {
		answer.body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPNGBytes))
		if err == nil && len(answer.body) == 0 {
			answer = trouble(http.StatusBadGateway, "empty screenshot")
		}
	} else {
		err = Decode(http.MaxBytesReader(w, r.Body, MaxCommandBytes), &meta)
		answer = jsonReply(http.StatusOK, meta.State)
		if meta.Error != "" {
			answer = trouble(http.StatusUnprocessableEntity, meta.Error)
		}
	}
	if readError(w, err) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.resultCall(r) != c {
		problem(w, http.StatusConflict, "command is no longer running")
		return
	}
	if answer.png != (b.pending.op == "screenshot.capture") && answer.code == http.StatusOK {
		answer = trouble(http.StatusBadGateway, "renderer returned the wrong result type")
	}
	if meta.State != nil {
		b.state = meta.State
	}
	b.finish(answer)
	w.WriteHeader(http.StatusNoContent)
}

func (b *broker) stateReply() reply {
	return jsonReply(http.StatusOK, struct {
		Online     bool   `json:"online"`
		State      *State `json:"state,omitempty"`
		Generation string `json:"generation,omitempty"`
	}{Online: b.lease != "", State: b.state, Generation: b.generation})
}

func (b *broker) snapshot(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	b.expire(time.Now())
	state := b.stateReply()
	b.mu.Unlock()
	state.write(w)
}

func (b *broker) publish() {
	close(b.wake)
	b.wake = make(chan struct{})
}

func (b *broker) events(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	if b.streams == 8 {
		b.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "too many event streams")
		return
	}
	b.streams++
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.streams--; b.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		b.mu.Lock()
		b.expire(time.Now())
		data, wake := b.stateReply().body, b.wake
		b.mu.Unlock()
		_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil || controller.Flush() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-r.Context().Done():
			return
		case <-wake:
		case <-tick.C:
		}
	}
}

// pageReport is one line the page sends to POST tab/log.
type pageReport struct {
	Tab    string `json:"tab"`
	Event  string `json:"event"`
	Detail string `json:"detail"`
}

// report logs one page report: the page's errors, WebGL context loss, the Go
// program's exit and load stages. It needs no lease, so a page whose program
// has stopped can still explain itself. At most maxReports reach the log per
// reportWindow; the rest are counted and the count is logged with the next
// accepted report.
func (b *broker) report(w http.ResponseWriter, r *http.Request) {
	var rep pageReport
	if readError(w, Decode(http.MaxBytesReader(w, r.Body, maxReportBytes), &rep)) {
		return
	}
	b.mu.Lock()
	now := time.Now()
	if now.Sub(b.reportsFrom) > reportWindow {
		b.reportsFrom, b.reports = now, 0
	}
	accept := b.reports < maxReports
	dropped := 0
	if accept {
		b.reports++
		dropped, b.dropped = b.dropped, 0
	} else {
		b.dropped++
	}
	b.mu.Unlock()
	if !accept {
		problem(w, http.StatusTooManyRequests, "too many page reports")
		return
	}
	attrs := []any{"tab", b.clean(rep.Tab, 16), "event", b.clean(rep.Event, 48), "detail", b.clean(rep.Detail, 4096)}
	if dropped != 0 {
		attrs = append(attrs, "droppedBefore", dropped)
	}
	b.log.Info("page report", attrs...)
	w.WriteHeader(http.StatusNoContent)
}

// clean bounds page text for the log and removes the token, in case a page
// echoes it.
func (b *broker) clean(s string, limit int) string {
	if b.token != "" {
		s = strings.ReplaceAll(s, b.token, "[redacted]")
	}
	return clip(s, limit)
}

// clip cuts s to at most limit bytes on a rune boundary and replaces control
// characters other than newline and tab, so one report cannot forge log lines.
func clip(s string, limit int) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

// short is the first six characters of a generation, enough to tell
// renderer connections apart in the log.
func short(generation string) string { return generation[:min(6, len(generation))] }
