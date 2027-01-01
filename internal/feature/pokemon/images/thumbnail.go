package images

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"

	_ "embed" // placeholder.png

	"golang.org/x/image/draw"
)

// ThumbSize is the longest side of thumbnails in pixels.
const ThumbSize = 256

// Thumbnail decodes a PNG and scales it down to fit ThumbSize x ThumbSize
// (aspect ratio kept, never enlarged) with Catmull-Rom, returning PNG bytes.
func Thumbnail(src []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil, errors.New("empty image")
	}
	if w > ThumbSize || h > ThumbSize {
		if w >= h {
			h = max(1, h*ThumbSize/w)
			w = ThumbSize
		} else {
			w = max(1, w*ThumbSize/h)
			h = ThumbSize
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	return out.Bytes(), nil
}
