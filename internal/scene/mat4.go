// Package scene is layer L2: the camera, its matrices, fit-to-bounds and the
// mapping from pointer and wheel events to camera changes. All values are
// float64, lengths are mm and angles are radians. It imports nothing from the
// rest of the viewer.
package scene

import "github.com/lestrrat-3d/r3"

// Mat4 is a 4x4 matrix in column-major order: element (row, col) is at index
// col*4+row, so a translation sits at indices 12 to 14.
type Mat4 [16]float64

// Identity returns the identity matrix.
func Identity() Mat4 {
	return Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

// Translation returns the matrix that moves a point by v.
func Translation(v r3.Vec) Mat4 {
	m := Identity()
	m[12], m[13], m[14] = v.X, v.Y, v.Z
	return m
}

// Mul returns the product a*b: b is applied first.
func (a Mat4) Mul(b Mat4) Mat4 {
	var out Mat4
	for col := range 4 {
		for row := range 4 {
			var sum float64
			for k := range 4 {
				// Force each product to round before the sum so the result
				// does not depend on whether the target fuses multiply-add.
				sum += float64(a[k*4+row] * b[col*4+k])
			}
			out[col*4+row] = sum
		}
	}
	return out
}

// Transform returns the homogeneous coordinates of the point p under a.
func (a Mat4) Transform(p r3.Vec) [4]float64 {
	var out [4]float64
	for row := range 4 {
		out[row] = float64(a[row]*p.X) + float64(a[4+row]*p.Y) + float64(a[8+row]*p.Z) + a[12+row]
	}
	return out
}
