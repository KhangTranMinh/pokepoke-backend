package fakes

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// Artwork is a small PNG, transparent or filled.
func Artwork(t *testing.T, transparent bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			if !transparent || (x > 3 && x < 12 && y > 3 && y < 12) {
				img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 100, A: 255})
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
