package api

// Raw/ViewThumbnail parity: PHP loadImage(...)+cropThumbnailImage(48,48) then
// show('png') — center-crop to a square, scale to 48x48, emit PNG.

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"  // decode registration
	_ "image/jpeg" // decode registration
	_ "image/png"  // decode registration
	"image/color"
	"image/png"

	"golang.org/x/image/webp" // decode registration (PHP GD webp parity)
)

const thumbBox = 48

func init() {
	// x/image/webp does not self-register (it cannot decode animated webp);
	// register the static decoder for image.Decode sniffing.
	image.RegisterFormat("webp", "RIFF????WEBPVP8", webp.Decode, webp.DecodeConfig)
}

// maxThumbPixels bounds decompression bombs: a tiny PNG/JPEG header can
// declare 60000x60000 and image.Decode would allocate ~1.4 GB RGBA (PHP is
// implicitly bounded by memory_limit + GD failing; Go must check explicitly).
// 16 MP (64 MB RGBA) is far above any real e-mail image.
const maxThumbPixels = 16_000_000

// makeThumbnail center-crops data to a square and resizes to 48x48 PNG.
func makeThumbnail(data []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, fmt.Errorf("image dimensions exceed thumbnail budget")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	dw, dh := b.Dx(), b.Dy()
	side := dw
	if dh < side {
		side = dh
	}
	// GD cropThumbnailImage: centered square crop
	x0 := b.Min.X + (dw-side)/2
	y0 := b.Min.Y + (dh-side)/2

	out := image.NewRGBA(image.Rect(0, 0, thumbBox, thumbBox))
	step := float64(side) / float64(thumbBox)
	for oy := 0; oy < thumbBox; oy++ {
		for ox := 0; ox < thumbBox; ox++ {
			// box-average the source area of this output pixel
			sx0 := float64(x0) + float64(ox)*step
			sy0 := float64(y0) + float64(oy)*step
			sx1 := sx0 + step
			sy1 := sy0 + step
			ix0, ix1 := int(sx0), int(sx1)
			iy0, iy1 := int(sy0), int(sy1)
			if ix1 <= ix0 {
				ix1 = ix0 + 1
			}
			if iy1 <= iy0 {
				iy1 = iy0 + 1
			}
			var r, g, bl, a, n uint64
			for y := iy0; y < iy1 && y < b.Max.Y; y++ {
				for x := ix0; x < ix1 && x < b.Max.X; x++ {
					cr, cg, cb, ca := src.At(x, y).RGBA()
					r += uint64(cr)
					g += uint64(cg)
					bl += uint64(cb)
					a += uint64(ca)
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			out.Set(ox, oy, color.NRGBA{
				R: uint8(r / n >> 8), G: uint8(g / n >> 8),
				B: uint8(bl / n >> 8), A: uint8(a / n >> 8),
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
