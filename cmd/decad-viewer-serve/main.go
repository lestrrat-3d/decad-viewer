// Command decad-viewer-serve builds the browser program and serves it, with a
// page and one body file, for local use:
//
//	go run ./cmd/decad-viewer-serve -body internal/fixture/testdata/corpus/current/plate-hole.dcs
//
// -body may be given several times; the page opens every file at start. With no
// -body the page starts empty and opens files from its Open button, by drag and
// drop, or from the sample scenes its empty state offers. The samples are
// files of the committed corpus, read from -samples (default
// internal/fixture/testdata/corpus/current); -samples "" offers none.
//
// It must run from inside the module, because it compiles ./cmd/decad-viewer
// with the installed Go toolchain.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/lestrrat-3d/decad-viewer/internal/serve"
	"github.com/lestrrat-3d/decad-viewer/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "decad-viewer-serve:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	online := flag.Bool("remote", false, "enable the remote control API")
	flag.String("remote-token", "", "remote control bearer token")
	noToken := flag.Bool("remote-no-token", false, "allow remote control without a token")
	var ts remote.Tailscale
	flag.Func("tailscale-user", "a Tailscale `login` that tailscale serve signs in without the token; may be repeated",
		func(v string) error { ts.Users = append(ts.Users, v); return nil })
	flag.Func("tailscale-host", "the `name` tailscale serve proxies from, such as box.example.ts.net; may be repeated",
		func(v string) error { ts.Hosts = append(ts.Hosts, v); return nil })
	var paths []string
	flag.Func("body", "a .dcs or .step file the page opens at start; may be repeated", func(v string) error {
		paths = append(paths, v)
		return nil
	})
	sampleDir := flag.String("samples", defaultSampleDir, "directory of the corpus files the sample scenes use; empty for none")
	flag.Parse()
	opts, err := remoteOptions(*addr, *online, remote.Token(flag.CommandLine, "remote-token"), *noToken, ts)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var bodies []serve.Body
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		bodies = append(bodies, serve.Body{Name: filepath.Base(path), Data: data})
	}

	dir, err := os.MkdirTemp("", "decad-viewer-site-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := buildSite(ctx, dir); err != nil {
		return err
	}

	samples, err := loadSamples(*sampleDir)
	if err != nil {
		return err
	}

	opts = append(opts, serve.WithLog(slog.New(slog.NewTextHandler(os.Stderr, nil))))
	srv, err := serve.New(*addr, os.DirFS(dir), bodies, samples, opts...)
	if err != nil {
		return err
	}
	ctrl, err := srv.Run(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("serving http://%s/\n", ctrl.Addr())
	if err := ctrl.Wait(); err != nil && !errors.Is(err, serve.ErrServerClosed) {
		return err
	}
	return nil
}

func remoteOptions(addr string, enabled bool, token string, noToken bool, ts remote.Tailscale) ([]func(*serve.Server), error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	loopback := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	if len(ts.Users) != 0 || len(ts.Hosts) != 0 {
		if !loopback || len(ts.Users) == 0 || len(ts.Hosts) == 0 || slices.Contains(ts.Users, "") || slices.Contains(ts.Hosts, "") {
			return nil, errors.New("-tailscale-user needs a loopback listen address and -tailscale-host, and each needs the other")
		}
		if !enabled && token == "" && !noToken {
			return nil, errors.New("-tailscale-user needs -remote")
		}
	}
	if token != "" && !noToken && strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("the viewer bearer token cannot contain whitespace")
	}
	if token == "" && !loopback && !noToken {
		return nil, errors.New("a non-loopback listen address requires -remote-token, DECAD_VIEWER_TOKEN, or -remote-no-token")
	}
	if noToken {
		fmt.Fprintln(os.Stderr, "WARNING: viewer remote control is open to anyone who can reach the server")
		token = ""
	}
	if !enabled && token == "" && !noToken {
		return nil, nil
	}
	opts := []func(*serve.Server){serve.WithRemote(token)}
	if len(ts.Users) != 0 {
		opts = append(opts, serve.WithTailscale(ts))
	}
	return opts, nil
}

// buildSite compiles the wasm program into dir and writes the page and
// wasm_exec.js next to it.
func buildSite(ctx context.Context, dir string) error {
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, "decad-viewer.wasm"), "./cmd/decad-viewer")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build the wasm program: %w\n%s", err, out)
	}

	goroot, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	execJS, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "wasm_exec.js"), execJS, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "index.html"), web.Index, 0o600)
}

// defaultSampleDir is the committed corpus, relative to the module root this
// command runs from.
const defaultSampleDir = "internal/fixture/testdata/corpus/current"

// sampleScenes names the sample scenes and their corpus files. The first has
// several bodies, so the exploded view has something to move apart.
var sampleScenes = []struct {
	title string
	files []string
}{
	{"Four parts: box, plate, cylinder, hollow cube", []string{"box.dcs", "plate-hole.dcs", "cylinder-rotated.dcs", "cavity.dcs"}},
	{"Assembly: plate, two blocks and a cone", []string{"assembly.step"}},
	{"Plate with a hole", []string{"plate-hole.dcs"}},
	{"Cone", []string{"cone.dcs"}},
	{"Open sheet", []string{"sheet-open.dcs"}},
}

// loadSamples reads the sample scenes' files from dir. An empty dir gives no
// samples; a missing file is an error.
func loadSamples(dir string) ([]serve.Sample, error) {
	if dir == "" {
		return nil, nil
	}
	samples := make([]serve.Sample, 0, len(sampleScenes))
	for _, sc := range sampleScenes {
		sm := serve.Sample{Title: sc.title, Bodies: make([]serve.Body, 0, len(sc.files))}
		for _, name := range sc.files {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return nil, fmt.Errorf("sample %q: %w (run from the module root, or pass -samples \"\")", sc.title, err)
			}
			sm.Bodies = append(sm.Bodies, serve.Body{Name: name, Data: data})
		}
		samples = append(samples, sm)
	}
	return samples, nil
}
