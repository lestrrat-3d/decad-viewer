package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	leaseTime   = 2 * time.Minute
	maxReceipts = 2048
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
	hash       [32]byte
	sent       bool
	done       chan struct{}
	reply      reply
}

type receipt struct {
	hash  [32]byte
	reply reply
}

type broker struct {
	mu, reading sync.Mutex
	lease       string
	until       time.Time
	claimed     time.Time
	state       *State
	pending     *call
	receipts    map[string]receipt
	wake        chan struct{}
	streams     map[chan string]struct{}
}

// Handler creates one broker for the lifetime of a server run.
func Handler(ctx context.Context, token string, loopback bool) http.Handler {
	b := new(broker)
	b.wake = make(chan struct{})
	b.receipts = make(map[string]receipt)
	b.streams = make(map[chan string]struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Prefix+"command", func(w http.ResponseWriter, r *http.Request) { b.command(ctx, w, r) })
	mux.HandleFunc("GET "+Prefix+"state", b.snapshot)
	mux.HandleFunc("GET "+Prefix+"events", func(w http.ResponseWriter, r *http.Request) { b.events(ctx, w, r) })
	mux.HandleFunc("POST "+Prefix+"tab", b.claim)
	mux.HandleFunc("DELETE "+Prefix+"tab", b.release)
	mux.HandleFunc("GET "+Prefix+"tab/next", func(w http.ResponseWriter, r *http.Request) { b.next(ctx, w, r) })
	mux.HandleFunc("PUT "+Prefix+"tab/state", b.update)
	mux.HandleFunc("PUT "+Prefix+"tab/result", b.complete)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !allowedOrigin(r, loopback) {
			problem(w, http.StatusForbidden, "invalid viewer host or origin")
			return
		}
		if token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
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

func allowedOrigin(r *http.Request, loopback bool) bool {
	if loopback {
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
	c := b.admit(w, r)
	b.reading.Unlock()
	if c == nil {
		return
	}
	timer := time.NewTimer(75 * time.Second)
	defer timer.Stop()
	select {
	case <-c.done:
		c.reply.write(w)
	case <-r.Context().Done():
	case <-ctx.Done():
	case <-timer.C:
		problem(w, http.StatusGatewayTimeout, "renderer did not reply; command outcome unknown")
	}
}

func (b *broker) admit(w http.ResponseWriter, r *http.Request) *call {
	id := strings.ToLower(r.Header.Get(KeyHeader))
	if !freshID(id, time.Now()) {
		problem(w, http.StatusBadRequest, "expected a fresh Idempotency-Key")
		return nil
	}
	b.mu.Lock()
	b.expire(time.Now())
	busy := b.pending != nil
	b.mu.Unlock()
	if busy {
		problem(w, http.StatusConflict, "viewer is busy")
		return nil
	}
	c := new(call)
	c.id, c.done = id, make(chan struct{})
	var cmd Command
	var err error
	if r.Header.Get("Content-Type") == "application/octet-stream" {
		name := r.URL.Query().Get("name")
		if name == "" || len(name) > 200 || strings.ContainsAny(name, "/\\\r\n") {
			problem(w, http.StatusBadRequest, "expected a display name without path separators")
			return nil
		}
		var args []byte
		args, err = json.Marshal(LoadArgs{Name: name})
		if readError(w, err) {
			return nil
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
		return nil
	}
	meta, err := json.Marshal(cmd)
	if readError(w, err) {
		return nil
	}
	c.op, c.header = cmd.Op, url.QueryEscape(string(meta))
	digest := sha256.Sum256(c.body)
	c.hash = sha256.Sum256(append(meta, digest[:]...))
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.expire(now)
	if previous, ok := b.receipts[id]; ok {
		if previous.hash != c.hash {
			problem(w, http.StatusConflict, "request ID already used for a different command")
		} else {
			previous.reply.write(w)
		}
		return nil
	}
	if b.lease == "" || b.pending != nil || len(b.receipts) >= maxReceipts {
		problem(w, http.StatusConflict, "viewer is busy or has no connected tab")
		return nil
	}
	b.pending = c
	close(b.wake)
	b.wake = make(chan struct{})
	return c
}

func (b *broker) expire(now time.Time) {
	if b.lease != "" && (now.After(b.until) || b.pending != nil && b.pending.sent && now.Sub(b.claimed) > leaseTime) {
		b.disconnect()
	}
	for id := range b.receipts {
		if !freshID(id, now) {
			delete(b.receipts, id)
		}
	}
}

func (b *broker) disconnect() {
	b.lease = ""
	if b.pending != nil {
		b.finish(trouble(http.StatusConflict, "renderer disconnected; command outcome unknown"))
	}
	b.publish("renderer.changed")
}

func (b *broker) finish(answer reply) {
	c := b.pending
	b.pending = nil
	c.reply = answer
	if answer.png {
		answer = trouble(http.StatusConflict, "screenshot already captured; use a new request ID")
	}
	b.receipts[c.id] = receipt{hash: c.hash, reply: answer}
	close(c.done)
	switch {
	case c.reply.code >= 400:
		b.publish("command.error")
	case c.op == "body.load":
		b.publish("body.loaded")
	case strings.HasPrefix(c.op, "camera."):
		b.publish("camera.changed")
	default:
		b.publish("command.completed")
	}
}

func (b *broker) tab(r *http.Request) bool {
	b.expire(time.Now())
	return b.lease != "" && subtle.ConstantTimeCompare([]byte(b.lease), []byte(r.Header.Get(TabHeader))) == 1
}

func (b *broker) claim(w http.ResponseWriter, r *http.Request) {
	var state State
	if readError(w, Decode(http.MaxBytesReader(w, r.Body, MaxCommandBytes), &state)) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expire(time.Now())
	if b.lease != "" {
		problem(w, http.StatusConflict, "another viewer tab is connected")
		return
	}
	b.lease, b.until = rand.Text(), time.Now().Add(leaseTime)
	b.state = &state
	b.publish("renderer.changed")
	jsonReply(http.StatusOK, map[string]string{"lease": b.lease}).write(w)
}

func (b *broker) release(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tab(r) {
		b.disconnect()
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
			c.sent, b.claimed = true, time.Now()
			payload := c.body
			c.body = nil
			b.mu.Unlock()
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

func (b *broker) update(w http.ResponseWriter, r *http.Request) {
	var state State
	if readError(w, Decode(http.MaxBytesReader(w, r.Body, MaxCommandBytes), &state)) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.tab(r) {
		problem(w, http.StatusConflict, "renderer lease expired")
		return
	}
	b.state = &state
	b.publish("state")
	w.WriteHeader(http.StatusNoContent)
}

func (b *broker) complete(w http.ResponseWriter, r *http.Request) {
	answer := reply{code: http.StatusOK, body: nil, png: r.Header.Get("Content-Type") == "image/png"}
	var meta struct {
		State *State `json:"state"`
		Error string `json:"error"`
	}
	var err error
	if answer.png {
		answer.body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPNGBytes))
		if err == nil {
			cfg, decodeErr := png.DecodeConfig(bytes.NewReader(answer.body))
			if decodeErr != nil || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > MaxPixels/cfg.Height {
				answer = trouble(http.StatusBadGateway, "invalid or oversized screenshot")
			}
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
	if !b.tab(r) || b.pending == nil || !b.pending.sent || b.pending.id != r.Header.Get(KeyHeader) {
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
		Online bool   `json:"online"`
		State  *State `json:"state,omitempty"`
	}{Online: b.lease != "", State: b.state})
}

func (b *broker) snapshot(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	b.expire(time.Now())
	state := b.stateReply()
	b.mu.Unlock()
	state.write(w)
}

func (b *broker) publish(event string) {
	data := fmt.Sprintf("event: %s\ndata: %s\n\n", event, b.stateReply().body)
	for ch := range b.streams {
		select {
		case ch <- data:
		default:
			delete(b.streams, ch)
			close(ch)
		}
	}
}

func (b *broker) events(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.expire(time.Now())
	if len(b.streams) >= 8 {
		b.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "too many event streams")
		return
	}
	ch := make(chan string, 8)
	ch <- fmt.Sprintf("event: state\ndata: %s\n\n", b.stateReply().body)
	b.streams[ch] = struct{}{}
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.streams, ch); b.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	controller := http.NewResponseController(w)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		data := ": keepalive\n\n"
		select {
		case <-ctx.Done():
			return
		case <-r.Context().Done():
			return
		case event, ok := <-ch:
			if !ok {
				return
			}
			data = event
		case <-tick.C:
			b.mu.Lock()
			b.expire(time.Now())
			b.mu.Unlock()
		}
		_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(w, data); err != nil || controller.Flush() != nil {
			return
		}
	}
}
