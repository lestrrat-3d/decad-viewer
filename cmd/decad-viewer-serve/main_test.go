package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// corpusDir is the committed corpus seen from this package's directory.
var corpusDir = filepath.Join("..", "..", defaultSampleDir)

func TestNonLoopbackRemoteOptions(t *testing.T) {
	_, err := remoteOptions("0.0.0.0:8080", false, "", false)
	require.Error(t, err)
	opts, err := remoteOptions("0.0.0.0:8080", false, "private-token", false)
	require.NoError(t, err)
	require.Len(t, opts, 1)
	opts, err = remoteOptions("0.0.0.0:8080", false, "", true)
	require.NoError(t, err)
	require.Len(t, opts, 1)
	opts, err = remoteOptions("127.0.0.1:8080", false, "", false)
	require.NoError(t, err)
	require.Empty(t, opts)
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
