package spacemouse

import "math"

// Rates at full deflection and sensitivity 1. They are powers of two so the
// tests can work the motion out by hand.
const (
	// FullScale is the axis value taken as full deflection. The device sends
	// about +-350 at its stop; larger values are clamped.
	FullScale = 350
	// PanRate is the pan, in view heights per second.
	PanRate = 0.5
	// OrbitRate is the orbit, in radians per second.
	OrbitRate = 2
	// ZoomRate is the zoom, in octaves per second.
	ZoomRate = 1
	// MaxStep is the longest frame time one motion step integrates, in
	// seconds, so a stalled page does not jump.
	MaxStep = 0.1
)

// Axis indexes into Config.Invert and the six-axis state.
const (
	AxisTx = iota
	AxisTy
	AxisTz
	AxisRx
	AxisRy
	AxisRz
	numAxes
)

// Config is how the six axes become camera motion.
type Config struct {
	// Enabled turns the camera motion and the button actions on.
	Enabled bool
	// Sensitivity multiplies every rate. It is kept in [MinSensitivity,
	// MaxSensitivity].
	Sensitivity float64
	// DeadZone is the fraction of full scale below which an axis reads zero.
	// The range above it is stretched to the full range. It is kept in
	// [0, MaxDeadZone].
	DeadZone float64
	// Pan, Orbit and Zoom enable each motion; false locks it.
	Pan, Orbit, Zoom bool
	// Dominant lets only the strongest of the six axes act.
	Dominant bool
	// Invert flips the sign of an axis, in the order Tx, Ty, Tz, Rx, Ry, Rz.
	Invert [numAxes]bool
}

// Bounds of the settings.
const (
	MinSensitivity = 0.05
	MaxSensitivity = 5
	MaxDeadZone    = 0.9
)

// DefaultConfig is the configuration a new page starts with.
func DefaultConfig() Config {
	return Config{
		Enabled: true, Sensitivity: 1, DeadZone: 0.1, Pan: true, Orbit: true, Zoom: true, Dominant: false,
		Invert: [numAxes]bool{},
	}
}

// Clamp returns the configuration with Sensitivity and DeadZone forced into
// range; a value that is not a number becomes the default.
func (c Config) Clamp() Config {
	d := DefaultConfig()
	if math.IsNaN(c.Sensitivity) {
		c.Sensitivity = d.Sensitivity
	}
	if math.IsNaN(c.DeadZone) {
		c.DeadZone = d.DeadZone
	}
	c.Sensitivity = max(MinSensitivity, min(MaxSensitivity, c.Sensitivity))
	c.DeadZone = max(0, min(MaxDeadZone, c.DeadZone))
	return c
}

// Motion is one step of camera motion, in the units of the session's
// Navigate: orbit in radians, pan in view heights, zoom in octaves.
type Motion struct {
	// Azimuth turns the model toward the right, as a drag to the right does.
	Azimuth float64
	// Elevation tilts the eye up, as a drag down does.
	Elevation float64
	// PanX and PanY move the content right and up.
	PanX, PanY float64
	// Zoom is positive to zoom in.
	Zoom float64
}

// Navigator holds the device state and the settings, and turns them into
// camera motion and button actions. It is not safe for concurrent use.
type Navigator struct {
	cfg     Config
	buttons ButtonMap
	axes    [numAxes]int16
	down    uint64
	// zooming holds the pan back from a zoom push until the cap is at rest.
	zooming bool
}

// NewNavigator returns a navigator with the default configuration and
// buttons.
func NewNavigator() *Navigator {
	return &Navigator{cfg: DefaultConfig(), buttons: DefaultButtons(), axes: [numAxes]int16{}, down: 0, zooming: false}
}

// Config returns the configuration.
func (n *Navigator) Config() Config { return n.cfg }

// SetConfig replaces the configuration, clamped.
func (n *Navigator) SetConfig(c Config) { n.cfg = c.Clamp() }

// Buttons returns the button map. It is shared: changes show at once.
func (n *Navigator) Buttons() *ButtonMap { return &n.buttons }

// Reset forgets the device state, so a device that went away leaves no motion
// or held button behind.
func (n *Navigator) Reset() {
	n.axes = [numAxes]int16{}
	n.down = 0
	n.zooming = false
}

// Apply takes one decoded report into the state. For a button report it
// returns the numbers of the buttons that went down with it, lowest first.
func (n *Navigator) Apply(r Report) []int {
	switch r.Kind {
	case KindTranslation:
		copy(n.axes[:AxisRx], r.Axes[:])
	case KindRotation:
		copy(n.axes[AxisRx:], r.Axes[:])
	case KindMotion:
		copy(n.axes[:AxisRx], r.Axes[:])
		copy(n.axes[AxisRx:], r.Rotation[:])
	case KindButtons:
		fresh := r.Buttons &^ n.down
		n.down = r.Buttons
		var out []int
		for b := range MaxButtons {
			if fresh&(1<<b) != 0 {
				out = append(out, b)
			}
		}
		return out
	case KindUnknown:
	}
	n.trackZoom()
	return nil
}

// trackZoom notes a zoom gesture. A hand pushing the cap to zoom also lifts or
// presses it, and tilts it, so Tx and Tz pass the dead zone during the push and
// while the cap springs back; as pan they would move the view off its centre.
// The gesture starts when no other translation is stronger than Ty and lasts
// until all three are back inside the dead zone.
func (n *Navigator) trackZoom() {
	c := n.cfg.Clamp()
	var a [AxisRx]float64
	for i := range a {
		a[i] = min(1, math.Abs(float64(n.axes[i]))/FullScale)
	}
	switch {
	case max(a[AxisTx], a[AxisTy], a[AxisTz]) <= c.DeadZone:
		n.zooming = false
	case c.Zoom && a[AxisTy] > c.DeadZone && a[AxisTy] >= max(a[AxisTx], a[AxisTz]):
		n.zooming = true
	}
}

// level returns the six axes after inversion and dead zone, each in [-1, 1].
func (n *Navigator) level() [numAxes]float64 {
	var out [numAxes]float64
	c := n.cfg.Clamp()
	for i, raw := range n.axes {
		v := max(-1, min(1, float64(raw)/FullScale))
		if c.Invert[i] {
			v = -v
		}
		a := math.Abs(v)
		if a <= c.DeadZone {
			continue
		}
		out[i] = math.Copysign((a-c.DeadZone)/(1-c.DeadZone), v)
	}
	// A report zooms or pans, never both: the zoom gesture if one is on, else
	// the pan if the cap is pushed that way.
	switch {
	case n.zooming && c.Zoom:
		out[AxisTx], out[AxisTz] = 0, 0
	case c.Pan && (out[AxisTx] != 0 || out[AxisTz] != 0):
		out[AxisTy] = 0
	}
	if c.Dominant {
		best := -1
		for i, v := range out {
			if v != 0 && (best < 0 || math.Abs(v) > math.Abs(out[best])) {
				best = i
			}
		}
		for i := range out {
			if i != best {
				out[i] = 0
			}
		}
	}
	if !c.Pan {
		out[AxisTx], out[AxisTz] = 0, 0
	}
	if !c.Zoom {
		out[AxisTy] = 0
	}
	if !c.Orbit {
		out[AxisRx], out[AxisRy], out[AxisRz] = 0, 0, 0
	}
	return out
}

// Active reports whether the camera would move: navigation is on and some
// axis is past the dead zone and not locked.
func (n *Navigator) Active() bool {
	if !n.cfg.Enabled {
		return false
	}
	return slicesAny(n.level())
}

func slicesAny(v [numAxes]float64) bool {
	for _, x := range v {
		if x != 0 {
			return true
		}
	}
	return false
}

// Motion returns the camera motion for a frame of dt seconds. A dt that is not
// positive, or is not a number, gives no motion, and one past MaxStep counts as
// MaxStep. Mapping, with the default signs: pushing right pans right, lifting
// the cap pans up, pushing it away zooms in, tilting it forward tips the eye
// up, and tilting it right or twisting it right turns the model to the right.
func (n *Navigator) Motion(dt float64) Motion {
	var m Motion
	if !n.cfg.Enabled || !(dt > 0) {
		return m
	}
	dt = min(dt, MaxStep)
	s := n.cfg.Clamp().Sensitivity * dt
	l := n.level()
	m.PanX = l[AxisTx] * PanRate * s
	m.PanY = -l[AxisTz] * PanRate * s
	m.Zoom = -l[AxisTy] * ZoomRate * s
	m.Elevation = l[AxisRx] * OrbitRate * s
	m.Azimuth = max(-1, min(1, l[AxisRy]+l[AxisRz])) * OrbitRate * s
	return m
}
