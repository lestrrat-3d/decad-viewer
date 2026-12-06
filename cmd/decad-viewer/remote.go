//go:build js && wasm

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

func (a *app) remoteState() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.s.Camera()
	projection := "perspective"
	if c.Projection == scene.Orthographic {
		projection = "orthographic"
	}
	bodies, _ := json.Marshal(a.s.BodyInfo())
	state, _ := json.Marshal(remote.State{
		Camera: remote.Camera{
			Projection: projection, Eye: []float64{c.Eye.X, c.Eye.Y, c.Eye.Z},
			Target: []float64{c.Target.X, c.Target.Y, c.Target.Z}, Up: []float64{c.Up.X, c.Up.Y, c.Up.Z},
			HalfHeightMM: c.HalfHeight, FovY: c.FovY,
		},
		Bodies: bodies,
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
	err = a.applyRemote(cmd)
	a.mu.Unlock()
	if err != nil {
		return err.Error()
	}
	a.schedule()
	a.notify()
	return ""
}

func (a *app) applyRemote(cmd remote.Command) error {
	switch cmd.Op {
	case "scene.clear":
		a.s.Clear()
	case "camera.fit":
		_, err := a.s.Command("fit", "")
		return err
	case "camera.preset":
		var args remote.PresetArgs
		_ = json.Unmarshal(cmd.Args, &args)
		_, err := a.s.Command("view", args.Name)
		return err
	case "camera.orbit":
		var args remote.OrbitArgs
		_ = json.Unmarshal(cmd.Args, &args)
		camera := a.s.Camera()
		camera.Orbit(args.Azimuth, args.Elevation)
		a.s.SetCamera(camera)
	case "camera.set":
		var args remote.Camera
		_ = json.Unmarshal(cmd.Args, &args)
		vec := func(v []float64) r3.Vec { return r3.Vec{X: v[0], Y: v[1], Z: v[2]} }
		camera := a.s.Camera()
		camera.Eye, camera.Target, camera.Up = vec(args.Eye), vec(args.Target), vec(args.Up)
		if _, _, _, ok := camera.Basis(); !ok {
			return errors.New("camera eye, target and up do not define a view")
		}
		if args.Projection == "orthographic" {
			camera.Projection, camera.HalfHeight = scene.Orthographic, args.HalfHeightMM
		} else {
			camera.Projection, camera.FovY = scene.Perspective, args.FovY
		}
		a.s.SetCamera(camera)
	default:
		return errors.New("command requires the page transport")
	}
	return nil
}
