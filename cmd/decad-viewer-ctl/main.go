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
	token := flag.String("token", os.Getenv("DECAD_VIEWER_TOKEN"), "viewer bearer token")
	id := flag.String("id", remote.NewRequestID(), "idempotency key to reuse after an uncertain result")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: decad-viewer-ctl [flags] state | load FILE | OP [JSON]")
		fmt.Fprintln(flag.CommandLine.Output(), "screenshot.capture writes PNG to stdout")
		flag.PrintDefaults()
	}
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 110*time.Second)
	defer cancel()
	if err := run(ctx, *base, *token, *id, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "decad-viewer-ctl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, base, token, id string, args []string) error {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("invalid viewer URL")
	}
	endpoint := strings.TrimRight(base, "/") + remote.Prefix
	method, contentType := http.MethodPost, "application/json"
	var body io.Reader
	switch {
	case len(args) == 1 && args[0] == "state":
		method, endpoint = http.MethodGet, endpoint+"state"
	case len(args) == 2 && args[0] == "load":
		f, err := os.Open(args[1])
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
		contentType, endpoint = "application/octet-stream", endpoint+"command?name="+url.QueryEscape(filepath.Base(args[1]))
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
		return errors.New("run with -help for usage")
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(remote.KeyHeader, id)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := new(http.Client)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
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
