// Command decad-viewer-ctl sends commands to an open viewer tab.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
)

func main() {
	base := flag.String("url", "http://127.0.0.1:8080", "viewer URL")
	flag.String("token", "", "viewer bearer token")
	id := flag.String("id", "", "idempotency key to reuse after an uncertain result")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 110*time.Second)
	defer cancel()
	if err := run(ctx, *base, remote.Token(flag.CommandLine, "token"), *id, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "decad-viewer-ctl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, base, token, id string, args []string) error {
	prefix := strings.TrimRight(base, "/") + remote.Prefix
	endpoint := prefix
	method, contentType := http.MethodPost, "application/json"
	var body io.Reader
	appendLoad := len(args) == 3 && args[0] == "load" && args[1] == "--append"
	switch {
	case len(args) == 1 && args[0] == "state":
		method, endpoint = http.MethodGet, endpoint+"state"
	case appendLoad || len(args) == 2 && args[0] == "load":
		path := args[len(args)-1]
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > remote.MaxAssetBytes {
			return errors.New("load requires a nonempty regular file up to 32 MiB")
		}
		query := url.Values{"name": {filepath.Base(path)}}
		if appendLoad {
			query.Set("append", "true")
		}
		contentType, endpoint = "application/octet-stream", endpoint+"command?"+query.Encode()
		body = io.LimitReader(f, remote.MaxAssetBytes+1)
	case len(args) == 1 || len(args) == 2:
		raw := json.RawMessage("{}")
		if len(args) == 2 {
			raw = json.RawMessage(args[1])
		}
		data, err := json.Marshal(remote.Command{Op: args[0], Args: raw})
		if err != nil {
			return err
		}
		endpoint, body = endpoint+"command", strings.NewReader(string(data))
	default:
		return errors.New("expected state, load [--append] FILE, or OP [JSON]")
	}
	client := new(http.Client)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	send := func(method, endpoint string, body io.Reader) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set(remote.KeyHeader, id)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return client.Do(req)
	}
	if method == http.MethodPost && id == "" {
		res, err := send(http.MethodGet, prefix+"state", nil)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		var state struct {
			Generation string `json:"generation"`
		}
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, remote.MaxCommandBytes)).Decode(&state) != nil || state.Generation == "" {
			return fmt.Errorf("viewer state: %s; a connected tab and valid credentials are required", res.Status)
		}
		id = state.Generation + "." + remote.NewRequestID()
	}
	res, err := send(method, endpoint, body)
	if err != nil {
		return fmt.Errorf("request %s: %w", id, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(res.Body, remote.MaxCommandBytes))
		return fmt.Errorf("request %s: %s %s", id, res.Status, message)
	}
	_, err = io.Copy(os.Stdout, res.Body)
	return err
}
