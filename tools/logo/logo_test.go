package main

import (
	"bytes"
	"encoding/xml"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The same Params give the same bytes, so a regenerated file shows no diff.
func TestFilesDeterministic(t *testing.T) {
	a, b := Files(Default), Files(Default)
	for name, body := range a {
		if !bytes.Equal(body, b[name]) {
			t.Errorf("%s: two runs differ", name)
		}
	}
}

func TestSVG(t *testing.T) {
	for name, body := range Files(Default) {
		if !strings.HasSuffix(name, ".svg") {
			continue
		}
		if len(body) >= 8<<10 {
			t.Errorf("%s: %d bytes, want under 8 KiB", name, len(body))
		}
		d := xml.NewDecoder(bytes.NewReader(body))
		for {
			_, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("%s: %v", name, err)
				break
			}
		}
	}
}

func TestPNG(t *testing.T) {
	sizes := map[string]int{
		"images/logo-512.png":                   512,
		"favicons/favicon-32x32.png":            32,
		"favicons/apple-touch-icon-180x180.png": 180,
	}
	files := Files(Default)
	for name := range files {
		if strings.HasSuffix(name, ".png") && sizes[name] == 0 {
			t.Errorf("%s: no expected size", name)
		}
	}
	for name, n := range sizes {
		img, err := png.Decode(bytes.NewReader(files[name]))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != n || b.Dy() != n {
			t.Errorf("%s: %dx%d, want %dx%d", name, b.Dx(), b.Dy(), n, n)
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%s: corner alpha %d, want transparent", name, a)
		}
		if n != 512 {
			continue
		}
		// Below the foot of the H, inside the badge, is plain blue.
		got := color.NRGBAModel.Convert(img.At(n/2, n*88/100)).(color.NRGBA)
		if want := hex(Solarized.Badge); got != want {
			t.Errorf("%s: badge pixel %v, want %v", name, got, want)
		}
	}
}

// The files under site/static are what Default renders, so a change to
// Default without a regeneration fails here. An SVG must match byte for
// byte. A PNG is compared by its pixels within pngTolerance, since its
// compressed bytes change from one Go release to the next and its pixels
// can differ by a few levels on a CPU that fuses multiply and add, such as
// arm64.
func TestGolden(t *testing.T) {
	for name, body := range Files(Default) {
		got, err := os.ReadFile(filepath.Join("..", "..", "site", "static", name))
		same := err == nil && bytes.Equal(got, body)
		if err == nil && !same && strings.HasSuffix(name, ".png") {
			same = pngClose(got, body)
		}
		if !same {
			t.Errorf("site/static/%s is not what Default renders; run go run ./tools/logo -out site/static", name)
		}
	}
}

// pngTolerance is how far one channel of a pixel may differ between the
// checked-in PNG and the rendered one. A change to the design moves whole
// shapes, which differ by far more.
const pngTolerance = 8

// pngClose reports whether two PNGs have the same size and every channel
// of every pixel within pngTolerance.
func pngClose(a, b []byte) bool {
	ia, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		return false
	}
	ib, err := png.Decode(bytes.NewReader(b))
	if err != nil || ia.Bounds() != ib.Bounds() {
		return false
	}
	r := ia.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			pa := color.NRGBAModel.Convert(ia.At(x, y)).(color.NRGBA)
			pb := color.NRGBAModel.Convert(ib.At(x, y)).(color.NRGBA)
			for i, ca := range []uint8{pa.R, pa.G, pa.B, pa.A} {
				cb := []uint8{pb.R, pb.G, pb.B, pb.A}[i]
				if d := int(ca) - int(cb); d > pngTolerance || d < -pngTolerance {
					return false
				}
			}
		}
	}
	return true
}

// The sketch is for review alone and is never published.
func TestNoSketch(t *testing.T) {
	for name := range Files(Default) {
		if strings.Contains(name, "sketch") {
			t.Errorf("%s: the sketch is not a published file", name)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "..", "site", "static", "images", "logo-sketch.svg")); err == nil {
		t.Error("site/static/images/logo-sketch.svg is checked in; remove it")
	}
}
