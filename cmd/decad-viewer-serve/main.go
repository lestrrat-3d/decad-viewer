// Command decad-viewer-serve builds the browser program and serves it, with a
// page and one body file, for local use:
//
//	go run ./cmd/decad-viewer-serve -body internal/fixture/testdata/corpus/current/plate-hole.dcs
//
// -body may be given several times; the page opens every file at start. With no
// -body the page starts empty and opens files from its Open button or by drag
// and drop.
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
	var paths []string
	flag.Func("body", "a .dcs or .step file the page opens at start; may be repeated", func(v string) error {
		paths = append(paths, v)
		return nil
	})
	flag.Parse()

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

	srv, err := serve.New(*addr, os.DirFS(dir), bodies)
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
