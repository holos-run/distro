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
	Panels:   7,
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

// Colors of the mark.
type Colors struct {
	Badge  string   // the disc
	Ink    string   // the H, every dot and every line
	Panels []string // the panels of the canopy, from left to right
}

// Spectrum is the full-color mark: a badge in Solarized base03, the
// background of the site, white ink, and the five panels in the bands of a
// spectrum split by a prism, after the cover of The Dark Side of the Moon,
// one panel for each of the seven colors of the rainbow.
var Spectrum = Colors{
	Badge: "#002b36",
	Ink:   "#ffffff",
	Panels: []string{
		"#e8352b", // red
		"#f4891f", // orange
		"#f9d423", // yellow
		"#3fae49", // green
		"#2a7fc1", // blue
		"#3f4aa8", // indigo
		"#8b3fa6", // violet
	},
}

type point struct{ X, Y float64 }

type dot struct {
	P point
	R float64
}

type line struct{ A, B point }

// geometry is the mark worked out from Params.
type geometry struct {
	Dots   []dot
	Lines  []line
	Panels [][]point    // each panel of the canopy as a polygon, from left to right
	Rects  [][4]float64 // the H as rectangles: x, y, width, height
	Letter string       // path data of the H, built from Rects
}

func (p Params) center() float64 { return p.Size / 2 }

func (p Params) geometry() geometry {
	var g geometry
	cx := p.center()
	hub := point{cx, p.HubY}
	ry := p.RimY - p.HubY
	g.Dots = append(g.Dots, dot{hub, p.HubDot})
	ribs := make([][]point, p.Panels+1) // each rib from the hub to its tip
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
		rib := []point{hub}
		for _, t := range p.Elbows {
			elbow := at(math.Acos(1 - t))
			g.Dots = append(g.Dots, dot{elbow, p.RibDot})
			g.Lines = append(g.Lines, line{rib[len(rib)-1], elbow})
			rib = append(rib, elbow)
		}
		tip := at(math.Pi / 2)
		g.Dots = append(g.Dots, dot{tip, p.TipDot})
		g.Lines = append(g.Lines, line{rib[len(rib)-1], tip})
		ribs[i] = append(rib, tip)
	}
	for i := 0; i < p.Panels; i++ {
		a, b := ribs[i][len(ribs[i])-1], ribs[i+1][len(ribs[i+1])-1]
		peak := point{(a.X + b.X) / 2, p.RimY - p.Scallop}
		g.Dots = append(g.Dots, dot{peak, p.EdgeDot})
		g.Lines = append(g.Lines, line{a, peak}, line{peak, b})
		// The panel runs down rib i from the hub, along the scallop, and
		// back up rib i+1 to the hub.
		panel := append([]point{}, ribs[i]...)
		panel = append(panel, peak)
		for k := len(ribs[i+1]) - 1; k > 0; k-- {
			panel = append(panel, ribs[i+1][k])
		}
		g.Panels = append(g.Panels, panel)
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

// ink writes the lines, the dots and the H, in whatever fill and stroke
// the enclosing group sets.
func (g geometry) ink(b *strings.Builder, p Params) {
	fmt.Fprintf(b, `<g stroke-linecap="round" stroke-width="%s">`, f(p.Line))
	for _, l := range g.Lines {
		fmt.Fprintf(b, `<line x1="%s" y1="%s" x2="%s" y2="%s"/>`, f(l.A.X), f(l.A.Y), f(l.B.X), f(l.B.Y))
	}
	b.WriteString(`</g><g stroke="none">`)
	for _, d := range g.Dots {
		fmt.Fprintf(b, `<circle cx="%s" cy="%s" r="%s"/>`, f(d.P.X), f(d.P.Y), f(d.R))
	}
	fmt.Fprintf(b, `<path d="%s"/></g>`, g.Letter)
}

// polygon is path data of a closed polygon.
func polygon(pts []point) string {
	var b strings.Builder
	for i, q := range pts {
		if i == 0 {
			b.WriteString("M")
		} else {
			b.WriteString("L")
		}
		fmt.Fprintf(&b, "%s %s", f(q.X), f(q.Y))
	}
	b.WriteString("Z")
	return b.String()
}

func open(b *strings.Builder, p Params, title string) {
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %s %s" role="img" aria-label="%s">`,
		f(p.Size), f(p.Size), title)
	fmt.Fprintf(b, `<title>%s</title>`, title)
}

// Full renders the mark in color: the badge, the panels of the canopy in
// their colors, and the lines, dots and H in ink over them.
func Full(p Params, c Colors) string {
	g := p.geometry()
	var b strings.Builder
	open(&b, p, "Holos")
	fmt.Fprintf(&b, `<path d="%s" fill="%s"/>`, p.disc(), c.Badge)
	for k, panel := range g.Panels {
		fmt.Fprintf(&b, `<path d="%s" fill="%s"/>`, polygon(panel), c.Panels[k%len(c.Panels)])
	}
	fmt.Fprintf(&b, `<g fill="%s" stroke="%s">`, c.Ink, c.Ink)
	g.ink(&b, p)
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
	g.ink(&b, p)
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
	g.ink(&b, p)
	b.WriteString("</g></svg>\n")
	return b.String()
}
