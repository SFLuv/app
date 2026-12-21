package main

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Pictures are drawn rather than stored, so there is nothing to license and
// nothing to carry in the repository. The same label always draws the same one.

func seedOf(label string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(label))
	return h.Sum32()
}

// hsl is enough of a color space to get pictures that look chosen.
func hsl(h, s, l float64) color.RGBA {
	h = math.Mod(h, 360) / 60
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch int(h) {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := l - c/2
	return color.RGBA{uint8((r + m) * 255), uint8((g + m) * 255), uint8((b + m) * 255), 255}
}

func mix(a, b color.RGBA, t float64) color.RGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t) }
	return color.RGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

// photo draws a landscape (sky, sun, hills) with the label on it, so it's
// obvious on screen which picture landed where.
func photo(label string, w, h int) []byte {
	seed := seedOf(label)
	hue := float64(seed % 360)
	top, low := hsl(hue, 0.55, 0.62), hsl(hue+40, 0.70, 0.84)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	sunX, sunY, sunR := float64(w)*(0.2+float64(seed>>8%60)/100), float64(h)*0.32, float64(h)*0.11

	hills := []color.RGBA{hsl(hue+150, 0.28, 0.52), hsl(hue+150, 0.32, 0.40), hsl(hue+150, 0.36, 0.29)}
	for x := 0; x < w; x++ {
		var ridge [3]float64
		for i := range ridge {
			phase := float64(seed>>(4*i)%100) / 10
			ridge[i] = float64(h) * (0.58 + 0.13*float64(i) +
				0.06*math.Sin(phase+float64(x)/float64(w)*(4+2*float64(i))) +
				0.02*math.Sin(phase*3+float64(x)/float64(w)*17))
		}
		for y := 0; y < h; y++ {
			c := mix(top, low, float64(y)/(float64(h)*0.75))
			if math.Hypot(float64(x)-sunX, float64(y)-sunY) < sunR {
				c = color.RGBA{255, 248, 225, 255}
			}
			for i, r := range ridge {
				if float64(y) > r {
					c = hills[i]
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	write(img, label, w/24, h-h/14, max(2, w/400), color.RGBA{255, 255, 255, 255})

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 78}); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// logo draws initials on a disc, on a transparent background.
func logo(label string, size int) []byte {
	hue := float64(seedOf(label) % 360)
	fill := hsl(hue, 0.50, 0.40)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	mid := float64(size) / 2
	for x := 0; x < size; x++ {
		for y := 0; y < size; y++ {
			if math.Hypot(float64(x)+0.5-mid, float64(y)+0.5-mid) <= mid {
				img.SetRGBA(x, y, fill)
			}
		}
	}
	initials := ""
	for _, word := range strings.Fields(asciiOnly(label)) {
		if len(initials) < 2 && word[0] >= 'A' && word[0] <= 'Z' {
			initials += word[:1]
		}
	}
	scale := size / 26
	write(img, initials, (size-7*scale*len(initials))/2, size/2+4*scale, scale, color.RGBA{255, 255, 255, 255})

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// write puts text on img with its baseline at (x, y), scaled up from a bitmap
// font. ASCII only: that's all the font has.
func write(img *image.RGBA, text string, x, y, scale int, c color.RGBA) {
	text = asciiOnly(text)
	small := image.NewRGBA(image.Rect(0, 0, 7*len(text), 13))
	(&font.Drawer{Dst: small, Src: image.NewUniform(c), Face: basicfont.Face7x13, Dot: fixed.P(0, 10)}).DrawString(text)
	at := image.Rect(x, y-10*scale, x+small.Bounds().Dx()*scale, y+3*scale)
	draw.NearestNeighbor.Scale(img, at, small, small.Bounds(), draw.Over, nil)
}
