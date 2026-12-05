//go:build ignore

// icongen draws the Pingo app icon: a firouzeh (turquoise) rounded square with a white ring
// and centre dot. It writes app/build/appicon.png (1024 px) and app/build/windows/icon.ico
// (16-256 px), plus packaging/linux/icons/pingo-<size>.png for Linux desktops. Run from the repository root: go run scripts/icongen/main.go
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

var (
	firouzeh = color.NRGBA{0x15, 0x9c, 0x94, 0xff}
	white    = color.NRGBA{0xff, 0xff, 0xff, 0xff}
)

// coverage of pixel (x, y) by shape f, sampled 4x4.
func coverage(x, y int, f func(fx, fy float64) bool) float64 {
	in := 0
	for sy := 0; sy < 4; sy++ {
		for sx := 0; sx < 4; sx++ {
			if f(float64(x)+(float64(sx)+0.5)/4, float64(y)+(float64(sy)+0.5)/4) {
				in++
			}
		}
	}
	return float64(in) / 16
}

func draw(size int) *image.NRGBA {
	n := float64(size)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	m := n * 0.04            // margin
	r := n * 0.22            // corner radius
	c := n / 2               // centre
	ringOut, ringIn := n*0.30, n*0.21
	dot := n * 0.085
	if size <= 24 { // small sizes: thicker ring, no dot, so it stays legible
		ringOut, ringIn, dot = n*0.32, n*0.19, 0
	}
	square := func(x, y float64) bool {
		x0, y0, x1, y1 := m, m, n-m, n-m
		if x < x0 || y < y0 || x > x1 || y > y1 {
			return false
		}
		cx := math.Max(x0+r, math.Min(x, x1-r))
		cy := math.Max(y0+r, math.Min(y, y1-r))
		return math.Hypot(x-cx, y-cy) <= r
	}
	mark := func(x, y float64) bool {
		d := math.Hypot(x-c, y-c)
		return (d <= ringOut && d >= ringIn) || d <= dot
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			a := coverage(x, y, square)
			if a == 0 {
				continue
			}
			w := coverage(x, y, mark)
			col := color.NRGBA{
				R: uint8(float64(firouzeh.R)*(1-w) + float64(white.R)*w),
				G: uint8(float64(firouzeh.G)*(1-w) + float64(white.G)*w),
				B: uint8(float64(firouzeh.B)*(1-w) + float64(white.B)*w),
				A: uint8(255 * a),
			}
			img.SetNRGBA(x, y, col)
		}
	}
	return img
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func main() {
	os.WriteFile("app/build/appicon.png", encode(draw(1024)), 0o644)

	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	var pngs [][]byte
	for _, s := range sizes {
		pngs = append(pngs, encode(draw(s)))
	}
	var ico bytes.Buffer
	binary.Write(&ico, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0
		}
		binary.Write(&ico, binary.LittleEndian, struct {
			W, H, Colors, Reserved uint8
			Planes, Bits           uint16
			Size, Offset           uint32
		}{dim, dim, 0, 0, 1, 32, uint32(len(pngs[i])), uint32(offset)})
		offset += len(pngs[i])
	}
	for _, p := range pngs {
		ico.Write(p)
	}
	os.WriteFile("app/build/windows/icon.ico", ico.Bytes(), 0o644)

	os.MkdirAll("packaging/linux/icons", 0o755)
	for _, s := range []int{32, 48, 64, 128, 256, 512} {
		os.WriteFile(fmt.Sprintf("packaging/linux/icons/pingo-%d.png", s), encode(draw(s)), 0o644)
	}
}
