package quiz

// Bóng đen: giữ nguyên độ trong suốt của ảnh gốc, mọi điểm ảnh (kể cả trong suốt) cùng một màu. Ảnh ghi ra chỉ
// có dữ liệu điểm ảnh: không metadata, không sót màu gốc ở phần trong suốt.

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

// Limits of a source image (the official artwork is 475 x 475).
const (
	maxSourceBytes = 8 << 20
	maxSourceSide  = 2048
)

// silhouetteColor is the one colour of every pixel; only alpha varies.
var silhouetteColor = color.NRGBA{R: 31, G: 31, B: 46}

// ErrNoTransparency means the image has no transparent background, so its
// silhouette would be a rectangle (or give nothing to guess).
var ErrNoTransparency = errors.New("quiz: image has no transparent background")

// Silhouette turns a PNG into its single-colour shape, alpha kept. At least a
// tenth of the image must be fully transparent and something must be visible.
func Silhouette(src []byte) ([]byte, error) {
	if len(src) > maxSourceBytes {
		return nil, fmt.Errorf("image is larger than %d bytes", maxSourceBytes)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(src)) // the size, before any pixel is allocated
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSourceSide || cfg.Height > maxSourceSide {
		return nil, fmt.Errorf("image of %d x %d is over %d x %d", cfg.Width, cfg.Height, maxSourceSide, maxSourceSide)
	}
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	transparent := 0
	for y := range b.Dy() {
		for x := range b.Dx() {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			c := silhouetteColor
			c.A = uint8(a >> 8) //nolint:gosec // a is at most 0xffff
			if c.A == 0 {
				transparent++
			}
			dst.SetNRGBA(x, y, c)
		}
	}
	if total := b.Dx() * b.Dy(); transparent*10 < total || transparent == total {
		return nil, ErrNoTransparency
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, fmt.Errorf("encode silhouette: %w", err)
	}
	return out.Bytes(), nil
}
