// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package plgoverview

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// The report's charts are drawn here as PNG images and sent inline (cid:), because an email
// client runs no script and Gmail drops SVG and data: images. They are drawn at twice the size
// they are shown at, so they stay sharp on a high-density screen, as a rounded card on the chart
// surface, so they read the same when a client darkens the page around them.
//
// The look follows the data-visualisation rules the Overview is held to: thin marks with a rounded
// data end and a square base, a recessive hairline grid, one colour for one series, a 2px gap
// (never an outline) between touching marks, ink for text and the data colour only on marks, and
// a part-to-whole donut only for a handful of parts. Only the standard library and
// golang.org/x/image are used (its vector rasteriser and OpenType reader, with the Go fonts it
// ships), so the report adds nothing outside the Go project.

const (
	// chartScale is how much larger than its shown size a chart is drawn.
	chartScale = 2
	// ChartWidth is the width, in pixels, a half-width chart is shown at. A full-width chart is twice
	// it, and a third-width one is FullWidth/3 less the gutters.
	ChartWidth = 520
	// FullWidth is the shown width of a full-width chart.
	FullWidth = ChartWidth * 2
	// ThirdWidth is the shown width of one of three charts in a row.
	ThirdWidth = 340

	// maxRows is the most bars a chart lists: the Overview's ten busiest and an "Other" bar, and one more.
	maxRows = 12
	// maxDonutParts is the most parts a donut shows; past it the smallest are one "Other" part.
	maxDonutParts = 6
)

func hex(rgb uint32) color.RGBA {
	return color.RGBA{uint8((rgb >> 16) & 0xff), uint8((rgb >> 8) & 0xff), uint8(rgb & 0xff), 255}
}

var (
	surfaceColor = hex(0xfcfcfb)
	borderColor  = hex(0xe6e5df)
	inkPrimary   = hex(0x0b0b0b)
	inkSecondary = hex(0x52514e)
	inkMuted     = hex(0x898781)
	gridColor    = hex(0xe9e8e2)
	baseColor    = hex(0xc3c2b7)

	// palette is the categorical order, validated for colour-vision differences, used for a chart
	// whose parts have no colour of their own. A bar chart of one series uses the first colour only.
	palette = []color.RGBA{
		hex(0x2a78d6), hex(0xeb6834), hex(0x1baf7a), hex(0xeda100), hex(0xe87ba4), hex(0x6250d6),
	}
	otherColor = hex(0xb9b8b0)

	// Outcome colours are statuses: good, warning, critical and no verdict.
	outcomeColors = []color.RGBA{hex(0x0ca30c), hex(0xfab219), hex(0xd03b3b), hex(0xb9b8b0)}
)

type weight int

const (
	regularWeight weight = iota
	mediumWeight
	boldWeight
)

var (
	fontsOnce sync.Once
	fontsErr  error
	fonts     [3]*opentype.Font
)

func loadFonts() error {
	fontsOnce.Do(func() {
		for i, ttf := range [][]byte{goregular.TTF, gomedium.TTF, gobold.TTF} {
			if fonts[i], fontsErr = opentype.Parse(ttf); fontsErr != nil {
				return
			}
		}
	})
	return fontsErr
}

// DonutHeight is the shown height a donut of n parts needs, so charts in a row can be drawn alike.
func DonutHeight(n int) int {
	n = min(n, maxDonutParts)
	return donutLegendTop + n*donutRow + 18
}

// BarsHeight is the shown height of a bar chart of n bars, with room for a subtitle when there is one.
func BarsHeight(n int, subtitle bool) int {
	return contentTop(subtitle) + min(n, maxRows)*barRow + 14
}

// StackedHeight is the shown height of the outcome chart of n rows.
func StackedHeight(n int) int { return contentTop(true) + min(n, maxRows)*barRow + 14 }

const (
	donutOuter, donutInner = 66.0, 47.0
	donutLegendTop         = 60 + 2*66 + 38
	donutRow               = 27
	// barThick is the thickness of a bar and barGap the surface between two neighbours: big bars that
	// all but touch, so a ranking reads as one block with its steps, not as thin lines in white space.
	barThick = 30.0
	barGap   = 2.0
	barRow   = barThick + barGap
)

func contentTop(subtitle bool) int {
	if subtitle {
		return 82
	}
	return 62
}

// Slice is one part of a donut or one bar.
type Slice struct {
	Label string
	Count int
}

// StackRow is one bar split into the four outcomes, in order: eligible, monitor, excluded, not assessed.
type StackRow struct {
	Label string
	Parts [4]int
}

// canvas is one image being drawn. Its coordinates are in shown pixels; the scale is applied here.
type canvas struct {
	img   *image.RGBA
	w, h  float64
	faces map[string]font.Face
}

// newCanvas opens a card w by h with a title and, when given, a muted subtitle under it.
func newCanvas(w, h int, title, subtitle string) (*canvas, error) {
	if err := loadFonts(); err != nil {
		return nil, fmt.Errorf("plgoverview: load font: %w", err)
	}
	c := &canvas{img: image.NewRGBA(image.Rect(0, 0, w*chartScale, h*chartScale)), w: float64(w), h: float64(h), faces: map[string]font.Face{}}
	// The card: a hairline border and the chart surface, with rounded corners over transparency.
	c.roundRect(0, 0, c.w, c.h, 12, 12, 12, 12, borderColor)
	c.roundRect(1, 1, c.w-2, c.h-2, 11, 11, 11, 11, surfaceColor)
	if title != "" {
		c.text(title, 22, 34, 15, inkPrimary, alignLeft, mediumWeight)
	}
	if subtitle != "" {
		c.text(subtitle, 22, 55, 12, inkMuted, alignLeft, regularWeight)
	}
	return c, nil
}

func (c *canvas) s(v float64) float64 { return v * chartScale }

// face is the font at a shown size and weight, cached.
func (c *canvas) face(size float64, w weight) font.Face {
	key := fmt.Sprintf("%v/%d", size, w)
	if f, ok := c.faces[key]; ok {
		return f
	}
	f, err := opentype.NewFace(fonts[w], &opentype.FaceOptions{Size: size * chartScale * 1.04, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		// The size is a constant and the font parsed, so this does not happen; draw nothing rather than fail.
		return nil
	}
	c.faces[key] = f
	return f
}

type align int

const (
	alignLeft align = iota
	alignRight
	alignCentre
)

// text draws s with its baseline at y, starting at x, ending at x, or centred on it.
func (c *canvas) text(s string, x, y, size float64, col color.RGBA, a align, w weight) {
	f := c.face(size, w)
	if f == nil {
		return
	}
	d := &font.Drawer{Dst: c.img, Src: image.NewUniform(col), Face: f}
	width := float64(d.MeasureString(s).Round()) / chartScale
	switch a {
	case alignRight:
		x -= width
	case alignCentre:
		x -= width / 2
	}
	d.Dot = fixed.P(int(math.Round(c.s(x))), int(math.Round(c.s(y))))
	d.DrawString(s)
}

// width is the shown width of s at size.
func (c *canvas) width(s string, size float64, w weight) float64 {
	f := c.face(size, w)
	if f == nil {
		return 0
	}
	d := &font.Drawer{Face: f}
	return float64(d.MeasureString(s).Round()) / chartScale
}

// fit cuts s with an ellipsis so it is at most max shown pixels wide.
func (c *canvas) fit(s string, size, max float64) string {
	if c.width(s, size, regularWeight) <= max {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		if cut := string(runes) + "…"; c.width(cut, size, regularWeight) <= max {
			return cut
		}
	}
	return "…"
}

// fill draws the closed path through the points (shown pixels), anti-aliased.
func (c *canvas) fill(col color.RGBA, pts [][2]float64) {
	if len(pts) < 3 {
		return
	}
	b := c.img.Bounds()
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	r.MoveTo(float32(c.s(pts[0][0])), float32(c.s(pts[0][1])))
	for _, p := range pts[1:] {
		r.LineTo(float32(c.s(p[0])), float32(c.s(p[1])))
	}
	r.ClosePath()
	r.Draw(c.img, b, image.NewUniform(col), image.Point{})
}

// arc is the points of a circle arc from angle a0 to a1 (radians, clockwise from the right).
func arc(cx, cy, r, a0, a1 float64) [][2]float64 {
	steps := int(math.Max(2, math.Ceil(math.Abs(a1-a0)/0.06)))
	pts := make([][2]float64, 0, steps+1)
	for i := 0; i <= steps; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(steps)
		pts = append(pts, [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return pts
}

// roundRect fills a rectangle whose corners (top-left, top-right, bottom-right, bottom-left) have the given radii.
func (c *canvas) roundRect(x, y, w, h, tl, tr, br, bl float64, col color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	clamp := func(r float64) float64 { return math.Max(0, math.Min(r, math.Min(w, h)/2)) }
	tl, tr, br, bl = clamp(tl), clamp(tr), clamp(br), clamp(bl)
	var pts [][2]float64
	corner := func(cx, cy, r, a0, a1 float64, sx, sy float64) {
		if r == 0 {
			pts = append(pts, [2]float64{sx, sy})
			return
		}
		pts = append(pts, arc(cx, cy, r, a0, a1)...)
	}
	corner(x+tl, y+tl, tl, math.Pi, 1.5*math.Pi, x, y)
	corner(x+w-tr, y+tr, tr, 1.5*math.Pi, 2*math.Pi, x+w, y)
	corner(x+w-br, y+h-br, br, 0, 0.5*math.Pi, x+w, y+h)
	corner(x+bl, y+h-bl, bl, 0.5*math.Pi, math.Pi, x, y+h)
	c.fill(col, pts)
}

func (c *canvas) circle(cx, cy, r float64, col color.RGBA) {
	c.fill(col, arc(cx, cy, r, 0, 2*math.Pi))
}

// hline is a one-pixel line across, on the grid.
func (c *canvas) hline(x, y, w float64, col color.RGBA) {
	r := image.Rect(int(math.Round(c.s(x))), int(math.Round(c.s(y))), int(math.Round(c.s(x+w))), int(math.Round(c.s(y)))+chartScale)
	draw.Draw(c.img, r, image.NewUniform(col), image.Point{}, draw.Src)
}

func (c *canvas) vline(x, y, h float64, col color.RGBA) {
	r := image.Rect(int(math.Round(c.s(x))), int(math.Round(c.s(y))), int(math.Round(c.s(x)))+chartScale, int(math.Round(c.s(y+h))))
	draw.Draw(c.img, r, image.NewUniform(col), image.Point{}, draw.Src)
}

func (c *canvas) png() ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, c.img); err != nil {
		return nil, fmt.Errorf("plgoverview: encode chart: %w", err)
	}
	return buf.Bytes(), nil
}

func total(parts []Slice) int {
	n := 0
	for _, p := range parts {
		n += p.Count
	}
	return n
}

// empty draws the note a chart with nothing in it shows.
func (c *canvas) empty() {
	c.text("Nothing to show for the period.", 22, c.h/2+8, 13, inkMuted, alignLeft, regularWeight)
}

// foldParts keeps the first max-1 parts and adds the rest together as one "Other" part, so a donut
// stays a handful of parts and the whole stays the whole.
func foldParts(parts []Slice, max int) []Slice {
	if len(parts) <= max {
		return parts
	}
	out := append([]Slice{}, parts[:max-1]...)
	rest := 0
	for _, p := range parts[max-1:] {
		rest += p.Count
	}
	return append(out, Slice{Label: "Other", Count: rest})
}

// Donut draws the parts as a thin ring, the total in its middle, and the legend under it: colour,
// label, count and share. Past six parts the smallest are one "Other" part (a part-to-whole ring is
// for a handful). The parts are 2px apart, never outlined.
func Donut(title string, parts []Slice, height int) ([]byte, error) {
	const w = ThirdWidth
	parts = foldParts(parts, maxDonutParts)
	h := max(height, DonutHeight(len(parts)))
	c, err := newCanvas(w, h, title, "")
	if err != nil {
		return nil, err
	}
	sum := total(parts)
	if sum == 0 {
		c.empty()
		return c.png()
	}
	cx, cy := float64(w)/2, 60+donutOuter
	live := 0
	for _, p := range parts {
		if p.Count > 0 {
			live++
		}
	}
	gap := 0.0
	if live > 1 {
		gap = 2.4 / ((donutOuter + donutInner) / 2) // a 2px gap on the ring's middle line
	}
	angle := -math.Pi / 2
	for i, p := range parts {
		if p.Count <= 0 {
			continue
		}
		sweep := 2 * math.Pi * float64(p.Count) / float64(sum)
		a0, a1 := angle+gap/2, angle+sweep-gap/2
		col := palette[i%len(palette)]
		if p.Label == "Other" {
			col = otherColor
		}
		pts := arc(cx, cy, donutOuter, a0, a1)
		inner := arc(cx, cy, donutInner, a1, a0)
		c.fill(col, append(pts, inner...))
		angle += sweep
	}
	// The total, the one big number of the card, centred in the ring.
	label := fmt.Sprintf("%d", sum)
	c.text(label, cx, cy+7, 24, inkPrimary, alignCentre, boldWeight)
	c.text("total", cx, cy+25, 11.5, inkMuted, alignCentre, regularWeight)

	y := float64(donutLegendTop)
	for i, p := range parts {
		col := palette[i%len(palette)]
		if p.Label == "Other" {
			col = otherColor
		}
		c.circle(26, y-4.5, 4.5, col)
		share := fmt.Sprintf("%d%%", int(math.Round(100*float64(p.Count)/float64(sum))))
		right := float64(w) - 22
		shareW := 40.0
		valueRight := right - shareW
		room := valueRight - c.width(fmt.Sprintf("%d", p.Count), 12.5, mediumWeight) - 12 - 40
		c.text(c.fit(p.Label, 12.5, room), 40, y, 12.5, inkSecondary, alignLeft, regularWeight)
		c.text(fmt.Sprintf("%d", p.Count), valueRight, y, 12.5, inkPrimary, alignRight, mediumWeight)
		c.text(share, right, y, 12, inkMuted, alignRight, regularWeight)
		y += donutRow
	}
	return c.png()
}

// Bars draws ranked horizontal bars of one series in one colour, each a thin bar with a rounded tip
// and a square base on a hairline, with its count at the tip. width is the shown width.
func Bars(title, subtitle string, parts []Slice, height, width int) ([]byte, error) {
	rows := min(len(parts), maxRows)
	h := max(height, BarsHeight(len(parts), subtitle != ""))
	c, err := newCanvas(width, h, title, subtitle)
	if err != nil {
		return nil, err
	}
	largest := 0
	for _, p := range parts {
		if p.Count > largest {
			largest = p.Count
		}
	}
	if largest == 0 {
		c.empty()
		return c.png()
	}
	top := float64(contentTop(subtitle != ""))
	labelW := math.Min(190, float64(width)*0.34)
	baseX := 22 + labelW + 12
	room := float64(width) - baseX - 60 // the count sits past the tip
	c.vline(baseX, top, float64(rows)*barRow-barGap, baseColor)
	for i, p := range parts {
		if i >= rows {
			break
		}
		y := top + float64(i)*barRow
		c.text(c.fit(p.Label, 12.5, labelW), 22, y+barThick/2+4.5, 12.5, inkSecondary, alignLeft, regularWeight)
		length := math.Max(6, room*float64(p.Count)/float64(largest))
		c.roundRect(baseX, y, length, barThick, 0, 5, 5, 0, palette[0])
		c.text(fmt.Sprintf("%d", p.Count), baseX+length+10, y+barThick/2+4.5, 12.5, inkPrimary, alignLeft, mediumWeight)
	}
	return c.png()
}

// niceMax rounds a count up to a clean top for an axis with the given number of steps.
func niceMax(v, steps int) int {
	if v <= steps {
		return steps
	}
	step := int(math.Ceil(float64(v) / float64(steps)))
	mag := 1
	for mag*10 <= step {
		mag *= 10
	}
	for _, m := range []int{1, 2, 5, 10} {
		if m*mag >= step {
			return m * mag * steps
		}
	}
	return step * steps
}

// day is "Mon 15" for a YYYY-MM-DD label, else the label as it is.
func day(label string) string {
	if t, err := time.Parse("2006-01-02", label); err == nil {
		return t.Format("Mon 2")
	}
	return label
}

// Trend draws one thin column per day over a hairline grid, labelling only the busiest day and the last.
func Trend(title, subtitle string, days []Slice) ([]byte, error) {
	const w, h = FullWidth, 300
	c, err := newCanvas(w, h, title, subtitle)
	if err != nil {
		return nil, err
	}
	largest := 0
	for _, d := range days {
		if d.Count > largest {
			largest = d.Count
		}
	}
	if len(days) == 0 || largest == 0 {
		c.empty()
		return c.png()
	}
	const steps = 3
	top := niceMax(largest, steps)
	left, right, plotTop, plotBottom := 58.0, 28.0, 84.0, 252.0
	plotW := float64(w) - left - right
	for i := 0; i <= steps; i++ {
		v := top * i / steps
		y := plotBottom - (plotBottom-plotTop)*float64(i)/steps
		col := gridColor
		if i == 0 {
			col = baseColor
		}
		c.hline(left, y, plotW, col)
		c.text(fmt.Sprintf("%d", v), left-12, y+4, 11.5, inkMuted, alignRight, regularWeight)
	}
	slot := plotW / float64(len(days))
	barW := slot - barGap // big columns, 2px apart
	peak := 0
	for i, d := range days {
		if d.Count > days[peak].Count {
			peak = i
		}
	}
	for i, d := range days {
		centre := left + slot*(float64(i)+0.5)
		height := (plotBottom - plotTop) * float64(d.Count) / float64(top)
		if d.Count > 0 {
			c.roundRect(centre-barW/2, plotBottom-height, barW, height, 4, 4, 0, 0, palette[0])
		}
		if i == peak || i == len(days)-1 {
			c.text(fmt.Sprintf("%d", d.Count), centre, plotBottom-height-9, 12.5, inkPrimary, alignCentre, mediumWeight)
		}
		c.text(day(d.Label), centre, plotBottom+22, 11.5, inkMuted, alignCentre, regularWeight)
	}
	return c.png()
}

// Stacked draws one thin bar per row split into the four outcomes, 2px apart, with a legend above
// and the row's total at its end. A row's bar is sized against the largest row.
func Stacked(title string, rows []StackRow, height, width int) ([]byte, error) {
	w := width
	n := min(len(rows), maxRows)
	h := max(height, StackedHeight(n))
	c, err := newCanvas(w, h, title, "")
	if err != nil {
		return nil, err
	}
	names := [4]string{"Eligible", "Monitor", "Excluded", "Not assessed"}
	lx := 22.0
	for i, name := range names {
		c.circle(lx+4.5, 55, 4.5, outcomeColors[i])
		c.text(name, lx+16, 59.5, 12.5, inkSecondary, alignLeft, regularWeight)
		lx += 16 + c.width(name, 12.5, regularWeight) + 26
	}
	largest := 0
	for _, r := range rows {
		if t := r.Parts[0] + r.Parts[1] + r.Parts[2] + r.Parts[3]; t > largest {
			largest = t
		}
	}
	if largest == 0 {
		c.empty()
		return c.png()
	}
	top := float64(contentTop(true))
	labelW, x0 := math.Min(190, float64(w)*0.28), 22.0
	baseX := x0 + labelW + 12
	room := float64(w) - baseX - 60
	c.vline(baseX, top, float64(n)*barRow-barGap, baseColor)
	for i, r := range rows {
		if i >= n {
			break
		}
		y := top + float64(i)*barRow
		c.text(c.fit(r.Label, 12.5, labelW), x0, y+barThick/2+4.5, 12.5, inkSecondary, alignLeft, regularWeight)
		sum := r.Parts[0] + r.Parts[1] + r.Parts[2] + r.Parts[3]
		var segs []int
		for k, v := range r.Parts {
			if v > 0 {
				segs = append(segs, k)
			}
		}
		x := baseX
		for si, k := range segs {
			part := room * float64(r.Parts[k]) / float64(largest)
			// A 2px gap of surface between parts: each is drawn 2px short of its share, but the last.
			drawW := part
			if si < len(segs)-1 {
				drawW = math.Max(1, part-2)
			}
			left, right := 0.0, 0.0
			if si == 0 {
				left = 5
			}
			if si == len(segs)-1 {
				right = 5
			}
			c.roundRect(x, y, drawW, barThick, left, right, right, left, outcomeColors[k])
			x += part
		}
		c.text(fmt.Sprintf("%d", sum), x+10, y+barThick/2+4.5, 12.5, inkPrimary, alignLeft, mediumWeight)
	}
	return c.png()
}

// Alt is the text a client shows in place of a chart: its title and the figures in it.
func Alt(title string, parts []Slice) string {
	var b strings.Builder
	b.WriteString(title)
	for i, p := range parts {
		if i == 0 {
			b.WriteString(": ")
		} else {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s %d", p.Label, p.Count)
	}
	return b.String()
}
