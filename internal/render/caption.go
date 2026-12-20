package render

import (
	"fmt"
	"image"
	"image/color"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	faceOnce sync.Once
	faceBase *opentype.Font
	faceErr  error
)

func boldFont() (*opentype.Font, error) {
	faceOnce.Do(func() {
		faceBase, faceErr = opentype.Parse(gobold.TTF)
	})
	return faceBase, faceErr
}

// captionImage draws one step's caption: the step's place in the run and what
// it says, on a dark pill, at a size set from the card rather than from the
// output. A video is watched at a third of its size as often as at full size,
// so the size is chosen so the words are still readable there.
func captionImage(n, total int, title string, cardW, cardH int) *image.RGBA {
	f, err := boldFont()
	if err != nil {
		return nil
	}
	size := float64(cardH) * 0.040
	if size < 15 {
		size = 15
	}
	if size > 44 {
		size = 44
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil
	}
	defer face.Close()

	text := fmt.Sprintf("%d / %d   %s", n, total, title)
	width := font.MeasureString(face, text).Ceil()
	ascent, descent := face.Metrics().Ascent.Ceil(), face.Metrics().Descent.Ceil()
	padX, padY := int(size*0.62), int(size*0.42)
	w, h := width+2*padX, ascent+descent+2*padY
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Premultiplied, as image.RGBA is: 62% black over whatever is behind it.
	ink := color.RGBA{0, 0, 0, 158}
	fillRoundRect(img, img.Bounds(), h/2, ink)
	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(color.RGBA{255, 255, 255, 255}),
		Face: face,
		Dot:  fixed.P(padX, padY+ascent),
	}
	d.DrawString(text)
	return img
}

// blendOver puts a premultiplied image onto dst at at, respecting its alpha.
func blendOver(dst *image.RGBA, at image.Point, src *image.RGBA) {
	b := src.Bounds()
	for y := 0; y < b.Dy(); y++ {
		dy := at.Y + y
		if dy < dst.Bounds().Min.Y || dy >= dst.Bounds().Max.Y {
			continue
		}
		row := dst.Pix[dy*dst.Stride:]
		for x := 0; x < b.Dx(); x++ {
			dx := at.X + x
			if dx < dst.Bounds().Min.X || dx >= dst.Bounds().Max.X {
				continue
			}
			si := y*src.Stride + x*4
			a := uint32(src.Pix[si+3])
			if a == 0 {
				continue
			}
			di := dx * 4
			ia := 255 - a
			row[di] = uint8(uint32(src.Pix[si]) + uint32(row[di])*ia/255)
			row[di+1] = uint8(uint32(src.Pix[si+1]) + uint32(row[di+1])*ia/255)
			row[di+2] = uint8(uint32(src.Pix[si+2]) + uint32(row[di+2])*ia/255)
			row[di+3] = 255
		}
	}
}
