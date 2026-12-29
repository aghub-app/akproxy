//go:build !server

package main

import (
	"math"
	"testing"
)

func TestTrayIconWithAlpha(t *testing.T) {
	origImg := decodePNG(t, trayIcon)
	dimmedImg := decodePNG(t, trayIconWithAlpha(trayIcon, trayStoppedAlpha))
	if origImg.Bounds() != dimmedImg.Bounds() {
		t.Fatalf("bounds changed: got %v want %v", dimmedImg.Bounds(), origImg.Bounds())
	}

	sawOpaque := false
	sawTransparent := false
	for y := origImg.Bounds().Min.Y; y < origImg.Bounds().Max.Y; y++ {
		for x := origImg.Bounds().Min.X; x < origImg.Bounds().Max.X; x++ {
			want := origImg.NRGBAAt(x, y)
			a := want.A
			want.A = uint8(math.Round(float64(a) * trayStoppedAlpha))
			if got := dimmedImg.NRGBAAt(x, y); got != want {
				t.Fatalf("dimmed pixel (%d,%d) = %v, want %v", x, y, got, want)
			}
			da := dimmedImg.NRGBAAt(x, y).A
			if a == 0 {
				sawTransparent = true
				if da != 0 {
					t.Fatalf("transparent pixel (%d,%d) gained alpha %d", x, y, da)
				}
			}
			if a == 255 {
				sawOpaque = true
				if da < 95 || da > 120 {
					t.Fatalf("opaque pixel (%d,%d) dimmed alpha = %d, want ~107", x, y, da)
				}
			}
		}
	}
	if !sawOpaque || !sawTransparent {
		t.Fatalf("expected both opaque and transparent pixels (opaque=%v transparent=%v)", sawOpaque, sawTransparent)
	}
	// Guard against solid-rectangle template icons (e.g. opaque white background
	// rendered by QuickLook): interior background & arrow cutout must be transparent.
	if a := origImg.NRGBAAt(32, 22).A; a > 10 {
		t.Fatalf("arrow cutout center (32,22) alpha = %d, want <= 10", a)
	}
	if a := origImg.NRGBAAt(12, 14).A; a > 10 {
		t.Fatalf("gap between nodes (12,14) alpha = %d, want <= 10", a)
	}
	if a := origImg.NRGBAAt(22, 6).A; a > 10 {
		t.Fatalf("top interior background (22,6) alpha = %d, want <= 10", a)
	}
}

func TestClampTrayHeight(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		{0, trayMinHeight},
		{100, trayMinHeight},
		{trayMinHeight, trayMinHeight},
		{280, 280},
		{trayMaxHeight, trayMaxHeight},
		{900, trayMaxHeight},
	}
	for _, tc := range cases {
		if got := clampTrayHeight(tc.in); got != tc.want {
			t.Errorf("clampTrayHeight(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestDarkForTheme(t *testing.T) {
	for _, test := range []struct {
		theme      string
		systemDark bool
		want       bool
	}{
		{"system", true, true},
		{"system", false, false},
		{"light", true, false},
		{"dark", false, true},
	} {
		if got := darkForTheme(test.theme, test.systemDark); got != test.want {
			t.Errorf("darkForTheme(%q, %t) = %t, want %t", test.theme, test.systemDark, got, test.want)
		}
	}
}
