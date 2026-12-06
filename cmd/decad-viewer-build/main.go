// Command decad-viewer-build creates an offline HTML viewer from the module root.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/lestrrat-3d/decad-viewer/web"
)

func main() {
	out := flag.String("o", "decad-viewer.html", "output HTML file")
	flag.Parse()
	if err := build(*out); err != nil {
		fmt.Fprintln(os.Stderr, "decad-viewer-build:", err)
		os.Exit(1)
	}
}

func build(output string) error {
	dir, err := os.MkdirTemp("", "decad-viewer-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	wasmPath := filepath.Join(dir, "viewer.wasm")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", wasmPath, "./cmd/decad-viewer")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build wasm: %w\n%s", err, out)
	}
	wasm, err := os.ReadFile(wasmPath)
	if err != nil {
		return err
	}
	root, err := exec.CommandContext(context.Background(), "go", "env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("find Go runtime: %w", err)
	}
	js, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	var compressed bytes.Buffer
	z := gzip.NewWriter(&compressed)
	if _, err := z.Write(wasm); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	page, err := makePage(string(web.Index), string(js), base64.StdEncoding.EncodeToString(compressed.Bytes()))
	if err != nil {
		return err
	}
	return os.WriteFile(output, []byte(page), 0o644)
}

func makePage(page, js, wasm string) (string, error) {
	replace := func(old, replacement string) error {
		if strings.Count(page, old) != 1 {
			return fmt.Errorf("page marker %q must occur exactly once", old)
		}
		page = strings.Replace(page, old, replacement, 1)
		return nil
	}
	if strings.Contains(strings.ToLower(js), "</script") {
		return "", fmt.Errorf("go runtime contains a closing script tag")
	}
	if err := replace(`<script src="wasm_exec.js"></script>`, "<script>\n"+js+"\n</script>"); err != nil {
		return "", err
	}
	start, end := "async function instantiate(go) {", "\n// initSamples"
	i, j := strings.Index(page, start), strings.Index(page, end)
	if i < 0 || j <= i || strings.Count(page, start) != 1 || strings.Count(page, end) != 1 {
		return "", fmt.Errorf("page instantiate markers missing or duplicated")
	}
	loader := `async function instantiate(go) {
  if (typeof DecompressionStream === "undefined") throw new Error("This browser needs DecompressionStream to open the offline viewer.");
  const bytes = Uint8Array.from(atob("` + wasm + `"), c => c.charCodeAt(0));
  const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
  return WebAssembly.instantiate(await new Response(stream).arrayBuffer(), go.importObject);
}
`
	page = page[:i] + loader + page[j:]
	for _, marker := range []string{
		" With nothing open, Load sample opens a sample scene.",
		"await Promise.all([loadStartupBodies(), initSamples()]);",
		`void initRemote().catch((e) => say("Remote control: " + e.message, true));`,
	} {
		if err := replace(marker, ""); err != nil {
			return "", err
		}
	}
	return page, nil
}
