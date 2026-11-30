// Command decad-viewer-serve builds the browser program and serves it, with a
// page and one body file, for local use:
//
//	go run ./cmd/decad-viewer-serve -body internal/fixture/testdata/corpus/current/plate-hole.dcs
//
// It must run from inside the module, because it compiles ./cmd/decad-viewer
// with the installed Go toolchain.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"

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
	bodyPath := flag.String("body", "", "a .dcs file served as the initial body")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var body []byte
	if *bodyPath != "" {
		var err error
		if body, err = os.ReadFile(*bodyPath); err != nil {
			return err
		}
	}

	dir, err := os.MkdirTemp("", "decad-viewer-site-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := buildSite(ctx, dir); err != nil {
		return err
	}

	srv, err := serve.New(*addr, os.DirFS(dir), body)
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
