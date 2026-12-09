package mcp

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngBytes(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownscaleToJPEG(t *testing.T) {
	// A phone-screenshot shape, scaled to the long side.
	out, w, h := mustDownscale(t, pngBytes(t, 1179, 2556, color.NRGBA{200, 10, 10, 255}), 1568)
	if h != 1568 || w != 1179*1568/2556 {
		t.Fatalf("got %dx%d", w, h)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" || cfg.Width != w || cfg.Height != h {
		t.Fatalf("output is %s %dx%d (%v)", format, cfg.Width, cfg.Height, err)
	}

	// Smaller than max_side: never upscaled.
	if _, w, h := mustDownscale(t, pngBytes(t, 300, 200, color.Black), 1568); w != 300 || h != 200 {
		t.Fatalf("upscaled to %dx%d", w, h)
	}

	// Transparent PNG flattens onto white, not black.
	out, _, _ = mustDownscale(t, pngBytes(t, 10, 10, color.NRGBA{0, 0, 0, 0}), 1568)
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := img.At(5, 5).RGBA(); r>>8 < 240 {
		t.Fatalf("transparent pixel came out %d, want white", r>>8)
	}

	if _, _, _, err := downscaleToJPEG([]byte("%PDF-1.4 not an image"), 1568); err == nil {
		t.Fatal("decoded a non-image")
	}
}

func mustDownscale(t *testing.T, data []byte, side int) ([]byte, int, int) {
	t.Helper()
	out, w, h, err := downscaleToJPEG(data, side)
	if err != nil {
		t.Fatal(err)
	}
	return out, w, h
}

func TestIsHEIC(t *testing.T) {
	for _, tc := range []struct {
		ct, name string
		want     bool
	}{
		{"image/heic", "IMG_1521.heic", true},
		{"application/octet-stream", "IMG_1.HEIC", true},
		{"image/heif", "x", true},
		{"application/pdf", "report.pdf", false},
	} {
		if got := isHEIC(tc.ct, tc.name); got != tc.want {
			t.Errorf("isHEIC(%q,%q) = %v", tc.ct, tc.name, got)
		}
	}
}
