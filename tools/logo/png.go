package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"

	"golang.org/x/image/vector"
)

// PNG renders the full-color mark n pixels square, from the same geometry as
// the SVG, so the two cannot drift. Outside the badge it is transparent.
func PNG(p Params, c Colors, n int) []byte {
	g := p.geometry()
	s := float32(float64(n) / p.Size)
	cx := p.center()

	disc := image.NewAlpha(image.Rect(0, 0, n, n))
	fill(disc, s, func(z *vector.Rasterizer, s float32) { circle(z, s, point{cx, cx}, p.Radius) })

	img := image.NewNRGBA(disc.Bounds())
	paint := func(m *image.Alpha, k string) {
		draw.DrawMask(img, img.Bounds(), image.NewUniform(hex(k)), image.Point{}, m, image.Point{}, draw.Over)
	}
	paint(disc, c.Badge)

	// The canopy is painted as the SVG draws it: every line, then the dots
	// part by part. Each shape is drawn over its mask on its own, so the
	// mask is their union whichever way each is wound.
	or := func(k, fallback string) string {
		if k == "" {
			return fallback
		}
		return k
	}
	lines := image.NewAlpha(disc.Bounds())
	for _, l := range g.Lines {
		// A line is a quadrilateral of width Line with a round cap at each
		// end, as stroke-linecap="round" draws it.
		dx, dy := l.B.X-l.A.X, l.B.Y-l.A.Y
		k := p.Line / 2 / math.Hypot(dx, dy)
		nx, ny := -dy*k, dx*k
		fill(lines, s, func(z *vector.Rasterizer, s float32) {
			poly(z, s, point{l.A.X + nx, l.A.Y + ny}, point{l.B.X + nx, l.B.Y + ny},
				point{l.B.X - nx, l.B.Y - ny}, point{l.A.X - nx, l.A.Y - ny})
		})
		fill(lines, s, func(z *vector.Rasterizer, s float32) { circle(z, s, l.A, p.Line/2) })
		fill(lines, s, func(z *vector.Rasterizer, s float32) { circle(z, s, l.B, p.Line/2) })
	}
	paint(lines, or(c.Lines, c.Ink))
	for _, part := range p.layers() {
		m := image.NewAlpha(disc.Bounds())
		for _, d := range g.Dots {
			if d.Part == part {
				fill(m, s, func(z *vector.Rasterizer, s float32) { circle(z, s, d.P, d.R) })
			}
		}
		paint(m, or(c.color(part), c.Ink))
	}

	h := image.NewAlpha(disc.Bounds())
	for _, r := range g.Rects {
		fill(h, s, func(z *vector.Rasterizer, s float32) {
			x, y, w, hh := r[0], r[1], r[2], r[3]
			poly(z, s, point{x, y}, point{x + w, y}, point{x + w, y + hh}, point{x, y + hh})
		})
	}
	paint(h, c.Ink)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err) // writing to memory cannot fail
	}
	return b.Bytes()
}

// fill rasterizes one shape, scaled by s, and draws it over the mask.
func fill(m *image.Alpha, s float32, shape func(*vector.Rasterizer, float32)) {
	b := m.Bounds()
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	shape(z, s)
	z.Draw(m, b, image.Opaque, image.Point{})
}

func poly(z *vector.Rasterizer, s float32, pts ...point) {
	z.MoveTo(float32(pts[0].X)*s, float32(pts[0].Y)*s)
	for _, q := range pts[1:] {
		z.LineTo(float32(q.X)*s, float32(q.Y)*s)
	}
	z.ClosePath()
}

// circle is four cubic Béziers, the usual approximation of a circle.
func circle(z *vector.Rasterizer, s float32, c point, radius float64) {
	const k = 0.5522847498
	x, y := float32(c.X)*s, float32(c.Y)*s
	r, kr := float32(radius)*s, float32(k*radius)*s
	z.MoveTo(x+r, y)
	z.CubeTo(x+r, y+kr, x+kr, y+r, x, y+r)
	z.CubeTo(x-kr, y+r, x-r, y+kr, x-r, y)
	z.CubeTo(x-r, y-kr, x-kr, y-r, x, y-r)
	z.CubeTo(x+kr, y-r, x+r, y-kr, x+r, y)
	z.ClosePath()
}

// hex parses a color written #rrggbb.
func hex(s string) color.NRGBA {
	if len(s) != 7 || s[0] != '#' {
		panic("logo: bad color " + s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		panic("logo: bad color " + s)
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}
}
