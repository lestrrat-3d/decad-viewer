// Package remote defines the viewer's HTTP control protocol.
package remote

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	Prefix            = "/api/v1/"
	MaxCommandBytes   = 32 << 10
	MaxAssetBytes     = 32 << 20
	MaxPNGBytes       = 8 << 20
	MaxPixels         = 4_000_000
	MaxBodies         = 128
	MaxTriangles      = 200_000
	MaxSceneTriangles = 2_000_000
	RetryWindow       = 15 * time.Minute
	KeyHeader         = "Idempotency-Key"
	TabHeader         = "X-Viewer-Tab"
)

type Command struct {
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

type LoadArgs struct {
	Name   string `json:"name"`
	Append bool   `json:"append,omitempty"`
}
type PresetArgs struct {
	Name string `json:"name"`
}
type OrbitArgs struct {
	Azimuth   float64 `json:"azimuth"`
	Elevation float64 `json:"elevation"`
}

type Camera struct {
	Projection   string    `json:"projection"`
	Eye          []float64 `json:"eye"`
	Target       []float64 `json:"target"`
	Up           []float64 `json:"up"`
	HalfHeightMM float64   `json:"halfHeightMM,omitempty"`
	FovY         float64   `json:"fovY,omitempty"`
}

type State struct {
	Camera    Camera          `json:"camera"`
	Bodies    json.RawMessage `json:"bodies"`
	BodyCount int             `json:"bodyCount"`
}

// Token reads the environment only when the flag was left unset.
func Token(flags *flag.FlagSet, name string) string {
	token := os.Getenv("DECAD_VIEWER_TOKEN")
	flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			token = f.Value.String()
		}
	})
	return token
}

// NewRequestID combines the issue time and 80 random bits.
func NewRequestID() string {
	var random [10]byte
	_, _ = rand.Read(random[:])
	return fmt.Sprintf("%012x%s", time.Now().UnixMilli(), hex.EncodeToString(random[:]))
}

func freshID(id string, now time.Time) bool {
	if len(id) != 32 {
		return false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return false
	}
	ms, err := strconv.ParseInt(id[:12], 16, 64)
	age := now.Sub(time.UnixMilli(ms))
	return err == nil && age <= RetryWindow && age >= -time.Minute
}

func Decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if _, err := d.Token(); err == nil {
		return errors.New("expected one JSON value")
	} else if err != io.EOF {
		return err
	}
	return nil
}

// Parse validates the command and normalizes arguments for deduplication.
func Parse(r io.Reader) (Command, error) {
	var cmd Command
	if err := Decode(r, &cmd); err != nil {
		return cmd, err
	}
	if len(cmd.Args) == 0 || cmd.Args[0] != '{' {
		return cmd, errors.New("args must be an object")
	}
	var args any
	switch cmd.Op {
	case "camera.preset":
		args = new(PresetArgs)
	case "camera.orbit":
		args = new(OrbitArgs)
	case "scene.clear", "camera.fit", "screenshot.capture":
		args = new(struct{})
	default:
		return cmd, fmt.Errorf("unknown command %q", cmd.Op)
	}
	if err := Decode(strings.NewReader(string(cmd.Args)), args); err != nil {
		return cmd, err
	}
	if a, ok := args.(*OrbitArgs); ok && (math.Abs(a.Azimuth) > 2*math.Pi || math.Abs(a.Elevation) > math.Pi) {
		return cmd, errors.New("orbit delta out of range")
	}
	var err error
	cmd.Args, err = json.Marshal(args)
	return cmd, err
}
