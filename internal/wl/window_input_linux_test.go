package wl

import (
	"image"
	"testing"
)

func TestMirrorInputUsesLaidOutImage(t *testing.T) {
	w := &Window{c: newClient(-1, ""), frameSize: image.Pt(960, 540), bannerHeight: 32}
	for _, tc := range []struct {
		window, origin, extent image.Point
	}{
		{image.Pt(1238, 697), image.Pt(28, 32), image.Pt(1182, 665)},
		{image.Pt(320, 520), image.Pt(0, 186), image.Pt(320, 180)},
	} {
		w.layoutFrame(tc.window.X, tc.window.Y)
		at := tc.origin.Mul(256).Add(tc.extent.Mul(128)).Add(image.Pt(16, 64))
		point, extent, inside := w.ImagePoint(at)
		if !inside || extent != tc.extent.Mul(256) || point != tc.extent.Mul(128).Add(image.Pt(16, 64)) {
			t.Fatalf("window %v: point %v, extent %v, inside %v", tc.window, point, extent, inside)
		}
		_, _, inside = w.ImagePoint(tc.origin.Mul(256).Sub(image.Pt(0, 1)))
		if inside {
			t.Fatalf("window %v: point above the image accepted", tc.window)
		}
		_, _, inside = w.ImagePoint(tc.origin.Add(tc.extent).Mul(256))
		if inside {
			t.Fatalf("window %v: point beyond the image accepted", tc.window)
		}
	}
}
