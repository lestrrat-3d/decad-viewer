package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

// corpusDir is the committed corpus seen from this package's directory.
var corpusDir = filepath.Join("..", "..", defaultSampleDir)

func TestNonLoopbackRemoteOptions(t *testing.T) {
	_, err := remoteOptions("0.0.0.0:8080", false, "", false, remote.Tailscale{Users: nil, Hosts: nil})
	require.Error(t, err)
	opts, err := remoteOptions("0.0.0.0:8080", false, "private-token", false, remote.Tailscale{Users: nil, Hosts: nil})
	require.NoError(t, err)
	require.Len(t, opts, 1)
	opts, err = remoteOptions("0.0.0.0:8080", false, "", true, remote.Tailscale{Users: nil, Hosts: nil})
	require.NoError(t, err)
	require.Len(t, opts, 1)
	opts, err = remoteOptions("127.0.0.1:8080", false, "", false, remote.Tailscale{Users: nil, Hosts: nil})
	require.NoError(t, err)
	require.Empty(t, opts)
}

// TestTailscaleOptions catches Tailscale sign-in accepted where it cannot work
// or with half its configuration: it needs a loopback address, both a login
// and a host, and remote control.
func TestTailscaleOptions(t *testing.T) {
	both := remote.Tailscale{Users: []string{"alice@example.com"}, Hosts: []string{"box.example.ts.net"}}
	opts, err := remoteOptions("127.0.0.1:8080", true, "", false, both)
	require.NoError(t, err)
	require.Len(t, opts, 2)
	for name, tc := range map[string]struct {
		addr   string
		remote bool
		ts     remote.Tailscale
	}{
		"network address": {"0.0.0.0:8080", true, both},
		"no host":         {"127.0.0.1:8080", true, remote.Tailscale{Users: both.Users, Hosts: nil}},
		"no login":        {"127.0.0.1:8080", true, remote.Tailscale{Users: nil, Hosts: both.Hosts}},
		"empty login":     {"127.0.0.1:8080", true, remote.Tailscale{Users: []string{""}, Hosts: both.Hosts}},
		"no remote":       {"127.0.0.1:8080", false, both},
	} {
		_, err := remoteOptions(tc.addr, tc.remote, "", false, tc.ts)
		require.Error(t, err, name)
	}
}

// TestLoadSamples catches sample scenes that do not match the corpus: the first
// scene has four bodies so the exploded view is usable, every body carries the
// bytes of the corpus file of its name, and the titles are the listed ones.
func TestLoadSamples(t *testing.T) {
	samples, err := loadSamples(corpusDir)
	require.NoError(t, err)
	require.Len(t, samples, len(sampleScenes))
	require.Len(t, samples[0].Bodies, 4)
	for i, sm := range samples {
		require.Equal(t, sampleScenes[i].title, sm.Title)
		require.Len(t, sm.Bodies, len(sampleScenes[i].files))
		for j, b := range sm.Bodies {
			require.Equal(t, sampleScenes[i].files[j], b.Name)
			want, err := os.ReadFile(filepath.Join(corpusDir, b.Name))
			require.NoError(t, err)
			require.Equal(t, len(want), len(b.Data), b.Name)
			require.True(t, bytes.Equal(want, b.Data), "%s differs from the corpus file", b.Name)
		}
	}
}

// TestLoadSamplesNone catches samples offered when they were turned off, and a
// wrong directory passing silently: an empty directory gives none, a directory
// without the files is an error.
func TestLoadSamplesNone(t *testing.T) {
	samples, err := loadSamples("")
	require.NoError(t, err)
	require.Empty(t, samples)
	_, err = loadSamples(t.TempDir())
	require.Error(t, err)
}
