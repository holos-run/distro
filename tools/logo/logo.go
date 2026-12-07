package main

import (
	"fmt"
	"math"
	"strings"
)

// Params are the numbers the mark is drawn from: a round badge, a canopy of
// dots joined by lines across its top, and a square H in its center. Every
// coordinate is in a square view box of Size units with the badge at its
// center.
type Params struct {
	Size   float64 // side of the view box
	Radius float64 // radius of the badge

	// The canopy is a dome seen from the side: the hub at its top, the rim
	// a straight line below it, Panels panels between Panels+1 ribs. It
	// has no shaft.
	HubY     float64   // y of the hub
	RimY     float64   // y of the rim, where the rib tips are
	CanopyRX float64   // half the width of the canopy at the rim
	Panels   int       // panels between the ribs; odd, so no rib is vertical
	Scallop  float64   // how far each scallop rises above the rim
	Elbows   []float64 // height of each elbow on a rib, as a fraction of the canopy's height from the hub

	HTop float64 // y of the top of the H
	HBot float64 // y of the foot of the H
	H    HStyle  // how the H is drawn

	HubDot  float64 // radius of the dot at the hub
	TipDot  float64 // radius of the dot at a rib tip
	RibDot  float64 // radius of the dot at the elbow of a rib
	EdgeDot float64 // radius of the dot at the peak of a scallop
	Line    float64 // width of the lines that join the dots
}

// Default is the mark as published.
var Default = Params{
	Size:     256,
	Radius:   120,
	HubY:     41,
	RimY:     109,
	CanopyRX: 98,
	Panels:   5,
	Scallop:  9,
	// Two layers of elbows at the golden sections of the height: the
	// first at 1/Phi^2 from the hub, the second at 1/Phi.
	Elbows: []float64{1 / (Phi * Phi), 1 / Phi},
	HTop:   126,
	HBot:   216,
	// A square sans H, taller than it is wide, its crossbar thinner than
	// its stems and a little above the middle.
	H:       HStyle{Width: 62, Stem: 14, Bar: 11, BarY: 0.46},
	HubDot:  7,
	TipDot:  6,
	RibDot:  4.5,
	EdgeDot: 3.5,
	Line:    3,
}

// Phi is the golden ratio.
var Phi = (1 + math.Sqrt(5)) / 2

// Colors of the mark. An empty color leaves the part in the color of the
// group around it, as Mono and Sketch use it.
type Colors struct {
	Badge string   // the disc
	Ink   string   // the H and the hub
	Lines string   // every line that joins two dots
	Rim   string   // the dots at the peaks of the scallops
	Ribs  []string // the dots of each rib, its elbows and its tip, from left to right
}

// Solarized is the full-color mark in the Solarized palette of the OIS
// brand: a base02 badge, a base3 H, hub and lines, base1 dots on the rim,
// and the dots of the ribs in the accent colors in the order of the
// rainbow.
var Solarized = Colors{
	Badge: "#073642",
	Ink:   "#fdf6e3",
	Lines: "#fdf6e3",
	Rim:   "#93a1a1",
	Ribs: []string{
		"#dc322f", // red
		"#cb4b16", // orange
		"#b58900", // yellow
		"#859900", // green
		"#268bd2", // blue
		"#6c71c4", // violet
	},
}

// The parts of the canopy that take a color of their own. A rib's part is
// its index from the left, 0 and up.
const (
	partRim = -1
	partHub = -2
)

// layers are the parts of the canopy in the order their dots are painted,
// over every line: the rim, each rib, then the hub.
func (p Params) layers() []int {
	l := []int{partRim}
	for i := 0; i <= p.Panels; i++ {
		l = append(l, i)
	}
	return append(l, partHub)
}

// color is the color of a part, or empty to inherit.
func (c Colors) color(part int) string {
	switch {
	case part == partRim:
		return c.Rim
	case part == partHub:
		return c.Ink
	case len(c.Ribs) > 0:
		return c.Ribs[part%len(c.Ribs)]
	}
	return ""
}

type point struct{ X, Y float64 }

type dot struct {
	P    point
	R    float64
	Part int
}

type line struct {
	A, B point
	Part int
}

// geometry is the mark worked out from Params.
type geometry struct {
	Dots   []dot
	Lines  []line
	Rects  [][4]float64 // the H as rectangles: x, y, width, height
	Letter string       // path data of the H, built from Rects
}

func (p Params) center() float64 { return p.Size / 2 }

func (p Params) geometry() geometry {
	var g geometry
	cx := p.center()
	hub := point{cx, p.HubY}
	ry := p.RimY - p.HubY
	g.Dots = append(g.Dots, dot{hub, p.HubDot, partHub})
	tips := make([]point, p.Panels+1)
	for i := 0; i <= p.Panels; i++ {
		// The tips are spaced evenly along the rim. Rib i bows out from
		// the hub to its tip as a quarter ellipse: phi runs from 0 at the
		// hub to pi/2 at the tip.
		reach := p.CanopyRX * (2*float64(i)/float64(p.Panels) - 1)
		at := func(phi float64) point {
			return point{cx + reach*math.Sin(phi), p.RimY - ry*math.Cos(phi)}
		}
		// The elbows sit on the rib at the heights Elbows names, as
		// fractions of the canopy's height from the hub.
		prev := hub
		for _, t := range p.Elbows {
			elbow := at(math.Acos(1 - t))
			g.Dots = append(g.Dots, dot{elbow, p.RibDot, i})
			g.Lines = append(g.Lines, line{prev, elbow, i})
			prev = elbow
		}
		tip := at(math.Pi / 2)
		tips[i] = tip
		g.Dots = append(g.Dots, dot{tip, p.TipDot, i})
		g.Lines = append(g.Lines, line{prev, tip, i})
	}
	for i := 0; i < p.Panels; i++ {
		a, b := tips[i], tips[i+1]
		peak := point{(a.X + b.X) / 2, p.RimY - p.Scallop}
		g.Dots = append(g.Dots, dot{peak, p.EdgeDot, partRim})
		g.Lines = append(g.Lines, line{a, peak, partRim}, line{peak, b, partRim})
	}
	g.Rects = p.letter()
	for _, r := range g.Rects {
		g.Letter += rect(r[0], r[1], r[2], r[3])
	}
	return g
}

// HStyle is how the H is drawn: two square stems and a crossbar. Each part
// is a rectangle; they overlap and are filled as one shape.
type HStyle struct {
	Width float64 // outer edge to outer edge of the stems
	Stem  float64 // thickness of a stem
	Bar   float64 // thickness of the crossbar
	BarY  float64 // center of the crossbar, as a fraction of the height from the top
}

// letter is the H as the rectangles that together make it, each as x, y,
// width and height, so the SVG and the PNG draw the same numbers.
func (p Params) letter() [][4]float64 {
	h := p.H
	cx := p.center()
	l, r := cx-h.Width/2, cx+h.Width/2
	top, bot := p.HTop, p.HBot
	by := top + (bot-top)*h.BarY
	return [][4]float64{
		{l, top, h.Stem, bot - top},
		{r - h.Stem, top, h.Stem, bot - top},
		{l + h.Stem/2, by - h.Bar/2, h.Width - h.Stem, h.Bar},
	}
}

// rect is path data of a rectangle, traced clockwise.
func rect(x, y, w, h float64) string {
	return fmt.Sprintf("M%s %sH%sV%sH%sZ", f(x), f(y), f(x+w), f(y+h), f(x))
}

// disc is path data of the badge as two half circles.
func (p Params) disc() string {
	c, r := p.center(), p.Radius
	return fmt.Sprintf("M%s %sA%s %s 0 1 1 %s %sA%s %s 0 1 1 %s %sZ",
		f(c-r), f(c), f(r), f(r), f(c+r), f(c), f(r), f(r), f(c-r), f(c))
}

// f formats a coordinate with at most two decimals and no trailing zeros,
// so the output is the same on every platform.
func f(v float64) string {
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if s == "-0" {
		s = "0"
	}
	return s
}

// ink writes the lines of the canopy, then its dots part by part, and then
// the H. Each takes its color from c, or from the enclosing group where c
// leaves it empty.
func (g geometry) ink(b *strings.Builder, p Params, c Colors) {
	group := func(k string) {
		if k != "" {
			fmt.Fprintf(b, `<g fill="%s" stroke="%s">`, k, k)
		} else {
			b.WriteString(`<g>`)
		}
	}
	group(c.Lines)
	fmt.Fprintf(b, `<g stroke-linecap="round" stroke-width="%s">`, f(p.Line))
	for _, l := range g.Lines {
		fmt.Fprintf(b, `<line x1="%s" y1="%s" x2="%s" y2="%s"/>`, f(l.A.X), f(l.A.Y), f(l.B.X), f(l.B.Y))
	}
	b.WriteString(`</g></g>`)
	for _, part := range p.layers() {
		group(c.color(part))
		b.WriteString(`<g stroke="none">`)
		for _, d := range g.Dots {
			if d.Part == part {
				fmt.Fprintf(b, `<circle cx="%s" cy="%s" r="%s"/>`, f(d.P.X), f(d.P.Y), f(d.R))
			}
		}
		b.WriteString(`</g></g>`)
	}
	fmt.Fprintf(b, `<path d="%s" stroke="none"/>`, g.Letter)
}

func open(b *strings.Builder, p Params, title string) {
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" role="img" aria-label="%s">`,
		f(p.Size), f(p.Size), title)
	fmt.Fprintf(b, `<title>%s</title>`, title)
}

// Full renders the mark in color: the badge, with the canopy and the H in
// ink over it.
func Full(p Params, c Colors) string {
	g := p.geometry()
	var b strings.Builder
	open(&b, p, "Holos")
	fmt.Fprintf(&b, `<path d="%s" fill="%s"/>`, p.disc(), c.Badge)
	fmt.Fprintf(&b, `<g fill="%s" stroke="%s">`, c.Ink, c.Ink)
	g.ink(&b, p, c)
	b.WriteString("</g></svg>\n")
	return b.String()
}

// Mono renders the mark in currentColor alone: the badge, with the canopy
// and the H cut out of it by a mask, so the page shows through them.
func Mono(p Params) string {
	g := p.geometry()
	var b strings.Builder
	open(&b, p, "Holos")
	fmt.Fprintf(&b, `<mask id="holos-cut" maskUnits="userSpaceOnUse" x="0" y="0" width="%s" height="%s">`, f(p.Size), f(p.Size))
	fmt.Fprintf(&b, `<path d="%s" fill="#fff"/><g fill="#000" stroke="#000">`, p.disc())
	g.ink(&b, p, Colors{})
	b.WriteString(`</g></mask>`)
	fmt.Fprintf(&b, `<path d="%s" fill="currentColor" mask="url(#holos-cut)"/>`, p.disc())
	b.WriteString("</svg>\n")
	return b.String()
}

// Sketch renders the geometry for review: the badge outline on light paper,
// the hub, the elbows, the rim and the top and foot of the H dashed, and
// the canopy and the H in ink.
func Sketch(p Params) string {
	g := p.geometry()
	var b strings.Builder
	open(&b, p, "Holos mark, geometry sketch")
	fmt.Fprintf(&b, `<rect width="%s" height="%s" fill="#fdf6e3"/>`, f(p.Size), f(p.Size))
	fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="#93a1a1" stroke-width="1"/>`, p.disc())
	ys := []float64{p.HubY, p.RimY, p.HTop, p.HBot}
	for _, t := range p.Elbows {
		ys = append(ys, p.HubY+(p.RimY-p.HubY)*t)
	}
	for _, y := range ys {
		fmt.Fprintf(&b, `<line x1="0" y1="%s" x2="%s" y2="%s" stroke="#dc322f" stroke-width="0.75" stroke-dasharray="4 3"/>`, f(y), f(p.Size), f(y))
	}
	b.WriteString(`<g fill="#073642" stroke="#073642">`)
	g.ink(&b, p, Colors{})
	b.WriteString("</g></svg>\n")
	return b.String()
}
