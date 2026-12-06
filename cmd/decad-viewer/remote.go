//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
)

func (a *app) remoteState() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.s.Camera()
	projection := "perspective"
	if c.Projection == scene.Orthographic {
		projection = "orthographic"
	}
	info := a.s.BodyInfo(64)
	for i := range info {
		info[i].Name = info[i].Name[:min(48, len(info[i].Name))]
	}
	bodies, _ := json.Marshal(info)
	state, _ := json.Marshal(remote.State{
		Camera: remote.Camera{
			Projection: projection, Eye: []float64{c.Eye.X, c.Eye.Y, c.Eye.Z},
			Target: []float64{c.Target.X, c.Target.Y, c.Target.Z}, Up: []float64{c.Up.X, c.Up.Y, c.Up.Z},
			HalfHeightMM: c.HalfHeight, FovY: c.FovY,
		},
		Bodies: bodies, BodyCount: a.s.NumBodies(),
	})
	return string(state)
}

func (a *app) remoteCommand(args []js.Value) string {
	if len(args) != 1 || args[0].Type() != js.TypeString {
		return "expected command JSON"
	}
	cmd, err := remote.Parse(strings.NewReader(args[0].String()))
	if err != nil {
		return err.Error()
	}
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	switch cmd.Op {
	case "scene.clear":
		a.s.Clear()
	case "camera.fit":
		_, err = a.s.Command("fit", "")
	case "camera.preset":
		var args remote.PresetArgs
		_ = json.Unmarshal(cmd.Args, &args)
		_, err = a.s.Command("view", args.Name)
	case "camera.orbit":
		var args remote.OrbitArgs
		_ = json.Unmarshal(cmd.Args, &args)
		camera := a.s.Camera()
		camera.Orbit(args.Azimuth, args.Elevation)
		a.s.SetCamera(camera)
	default:
		err = errors.New("command requires the page transport")
	}
	a.mu.Unlock()
	if err != nil {
		return err.Error()
	}
	a.schedule()
	a.notify()
	return ""
}
