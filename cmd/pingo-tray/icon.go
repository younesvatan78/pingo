package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"runtime"
)

// Tray icons are drawn at start-up rather than shipped as files: a ring for "off", a
// filled turquoise disc for "on", a saffron ring while connecting.
var (
	firouzeh = color.NRGBA{0x15, 0x9c, 0x94, 0xff}
	saffron  = color.NRGBA{0xd9, 0x9a, 0x1e, 0xff}
	slate    = color.NRGBA{0x8a, 0x96, 0x93, 0xff}
)

func iconOff() []byte        { return ico(ring(slate)) }
func iconOn() []byte         { return ico(disc(firouzeh)) }
func iconConnecting() []byte { return ico(ring(saffron)) }

const size = 32

// cover returns how much of the pixel at (x, y) lies within radius r of the centre,
// sampled 4x4 for smooth edges.
func cover(x, y int, r float64) float64 {
	c := float64(size) / 2
	in := 0
	for sy := 0; sy < 4; sy++ {
		for sx := 0; sx < 4; sx++ {
			dx := float64(x) + (float64(sx)+0.5)/4 - c
			dy := float64(y) + (float64(sy)+0.5)/4 - c
			if math.Hypot(dx, dy) <= r {
				in++
			}
		}
	}
	return float64(in) / 16
}

func paint(f func(x, y int) float64, col color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if a := f(x, y); a > 0 {
				c := col
				c.A = uint8(float64(col.A) * a)
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

func disc(col color.NRGBA) *image.NRGBA {
	return paint(func(x, y int) float64 { return cover(x, y, 14) }, col)
}

func ring(col color.NRGBA) *image.NRGBA {
	return paint(func(x, y int) float64 { return cover(x, y, 14) - cover(x, y, 9.5) }, col)
}

// ico wraps a PNG in an ICO container (supported by Windows since Vista). Linux tray hosts
// take the PNG itself.
func ico(img image.Image) []byte {
	var p bytes.Buffer
	png.Encode(&p, img)
	if runtime.GOOS != "windows" {
		return p.Bytes()
	}
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, struct{ Reserved, Type, Count uint16 }{0, 1, 1})
	binary.Write(&b, binary.LittleEndian, struct {
		W, H, Colors, Reserved uint8
		Planes, Bits           uint16
		Size, Offset           uint32
	}{size, size, 0, 0, 1, 32, uint32(p.Len()), 6 + 16})
	b.Write(p.Bytes())
	return b.Bytes()
}
