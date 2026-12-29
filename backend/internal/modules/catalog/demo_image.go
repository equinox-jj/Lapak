package catalog

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

const demoImageSize = 800

// The tones of a drawing: the backdrop, the product's colour and a darker one.
const (
	toneMat = iota
	toneMain
	toneDark
)

// mark is a filled shape in a square of 100 by 100.
type mark struct {
	ellipse        bool
	x0, y0, x1, y1 float64
	tone           uint8
}

var (
	drawShirt = []mark{
		{x0: 14, y0: 22, x1: 86, y1: 42, tone: toneDark},
		{x0: 29, y0: 22, x1: 71, y1: 84, tone: toneMain},
		{ellipse: true, x0: 40, y0: 14, x1: 60, y1: 32, tone: toneMat},
	}
	drawShoe = []mark{
		{x0: 18, y0: 34, x1: 46, y1: 66, tone: toneMain},
		{ellipse: true, x0: 24, y0: 44, x1: 86, y1: 88, tone: toneMain},
		{x0: 14, y0: 66, x1: 90, y1: 92, tone: toneMat},
		{x0: 16, y0: 66, x1: 88, y1: 73, tone: toneDark},
	}
	drawHat = []mark{
		{ellipse: true, x0: 30, y0: 26, x1: 70, y1: 86, tone: toneMain},
		{x0: 28, y0: 62, x1: 72, y1: 88, tone: toneMat},
		{ellipse: true, x0: 10, y0: 52, x1: 90, y1: 72, tone: toneDark},
	}
	drawBag = []mark{
		{ellipse: true, x0: 34, y0: 14, x1: 66, y1: 54, tone: toneDark},
		{ellipse: true, x0: 39, y0: 19, x1: 61, y1: 49, tone: toneMat},
		{x0: 24, y0: 34, x1: 76, y1: 84, tone: toneMain},
		{x0: 34, y0: 56, x1: 66, y1: 74, tone: toneDark},
	}
	drawBox = []mark{
		{x0: 18, y0: 30, x1: 82, y1: 72, tone: toneMain},
		{x0: 18, y0: 44, x1: 82, y1: 47, tone: toneDark},
	}
	drawCushion = []mark{
		{x0: 20, y0: 20, x1: 80, y1: 80, tone: toneMain},
		{ellipse: true, x0: 38, y0: 38, x1: 62, y1: 62, tone: toneDark},
	}
	drawMug = []mark{
		{ellipse: true, x0: 56, y0: 36, x1: 86, y1: 68, tone: toneDark},
		{ellipse: true, x0: 63, y0: 43, x1: 79, y1: 61, tone: toneMat},
		{x0: 24, y0: 28, x1: 68, y1: 78, tone: toneMain},
	}
	drawTeapot = []mark{
		{ellipse: true, x0: 60, y0: 34, x1: 92, y1: 68, tone: toneDark},
		{ellipse: true, x0: 67, y0: 41, x1: 85, y1: 61, tone: toneMat},
		{x0: 8, y0: 40, x1: 34, y1: 48, tone: toneDark},
		{ellipse: true, x0: 22, y0: 28, x1: 76, y1: 80, tone: toneMain},
		{ellipse: true, x0: 44, y0: 20, x1: 54, y1: 30, tone: toneDark},
	}
	drawBowl = []mark{
		{ellipse: true, x0: 14, y0: 10, x1: 86, y1: 80, tone: toneMain},
		{x0: 10, y0: 8, x1: 90, y1: 44, tone: toneMat},
		{x0: 14, y0: 42, x1: 86, y1: 47, tone: toneDark},
		{x0: 38, y0: 78, x1: 62, y1: 83, tone: toneDark},
	}
	drawBoard = []mark{
		{x0: 44, y0: 12, x1: 56, y1: 32, tone: toneMain},
		{x0: 28, y0: 28, x1: 72, y1: 88, tone: toneMain},
		{ellipse: true, x0: 47, y0: 15, x1: 53, y1: 21, tone: toneMat},
		{x0: 36, y0: 36, x1: 38, y1: 80, tone: toneDark},
	}
	drawLamp = []mark{
		{ellipse: true, x0: 26, y0: 14, x1: 74, y1: 82, tone: toneMain},
		{x0: 20, y0: 48, x1: 80, y1: 90, tone: toneMat},
		{x0: 48, y0: 48, x1: 52, y1: 82, tone: toneDark},
		{x0: 36, y0: 81, x1: 64, y1: 86, tone: toneDark},
	}
	drawVase = []mark{
		{x0: 42, y0: 18, x1: 58, y1: 50, tone: toneMain},
		{x0: 38, y0: 16, x1: 62, y1: 20, tone: toneDark},
		{ellipse: true, x0: 28, y0: 36, x1: 72, y1: 86, tone: toneMain},
	}
	drawBook = []mark{
		{x0: 26, y0: 16, x1: 74, y1: 84, tone: toneMain},
		{x0: 26, y0: 16, x1: 34, y1: 84, tone: toneDark},
	}
	drawPouch = []mark{
		{x0: 28, y0: 18, x1: 72, y1: 86, tone: toneMain},
		{x0: 28, y0: 18, x1: 72, y1: 26, tone: toneDark},
		{ellipse: true, x0: 38, y0: 42, x1: 62, y1: 66, tone: toneMat},
	}
)

// drawPNG paints the marks over each other, first one first.
func drawPNG(marks []mark, base color.RGBA) ([]byte, error) {
	dark := color.RGBA{base.R / 10 * 7, base.G / 10 * 7, base.B / 10 * 7, 0xFF}
	mat := color.RGBA{0xEE, 0xF0, 0xF4, 0xFF} // of the design system
	palette := color.Palette{mat, base, dark}
	img := image.NewPaletted(image.Rect(0, 0, demoImageSize, demoImageSize), palette)

	const scale = demoImageSize / 100.0
	for _, m := range marks {
		centerX, centerY := (m.x0+m.x1)/2, (m.y0+m.y1)/2
		for y := int(m.y0 * scale); y < int(m.y1*scale); y++ {
			half := (m.x1 - m.x0) / 2
			if m.ellipse {
				d := ((float64(y)+0.5)/scale - centerY) / ((m.y1 - m.y0) / 2)
				half *= math.Sqrt(max(0, 1-d*d))
			}

			for x := int((centerX - half) * scale); x < int((centerX+half)*scale); x++ {
				img.SetColorIndex(x, y, m.tone)
			}
		}
	}

	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, fmt.Errorf("encode demo image: %w", err)
	}

	return b.Bytes(), nil
}
