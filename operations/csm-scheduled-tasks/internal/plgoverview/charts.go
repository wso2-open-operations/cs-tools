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
	"math"
	"strings"

	"github.com/wcharczuk/go-chart/v2"
	"github.com/wcharczuk/go-chart/v2/drawing"
)

// The report's charts are drawn here as PNG images and sent inline (cid:), because an email
// client runs no script and Gmail drops SVG and data: images. They are drawn at twice the size
// they are shown at, so they stay sharp on a high-density screen, on an opaque light card so
// they read the same when a client darkens the page around them.

const (
	// chartScale is how much larger than its shown size a chart is drawn.
	chartScale = 2
	// ChartWidth is the width, in pixels, a half-width chart is shown at; a full-width one is twice it.
	ChartWidth = 520
)

var (
	cardColor   = drawing.ColorFromHex("ffffff")
	borderColor = drawing.ColorFromHex("dfe3e8")
	titleColor  = drawing.ColorFromHex("0b1633")
	textColor   = drawing.ColorFromHex("465868")
	mutedColor  = drawing.ColorFromHex("8a8f98")
	trackColor  = drawing.ColorFromHex("eef0f3")

	// palette colours the slices and bars of a chart that has no meaning of its own per colour.
	palette = []drawing.Color{
		drawing.ColorFromHex("2f6fdb"), drawing.ColorFromHex("12a594"), drawing.ColorFromHex("f2a93b"),
		drawing.ColorFromHex("8e5bd9"), drawing.ColorFromHex("e5604d"), drawing.ColorFromHex("4cb782"),
		drawing.ColorFromHex("5a8dee"), drawing.ColorFromHex("d36fb0"), drawing.ColorFromHex("9aa3ad"),
	}
	// Outcome colours, the Overview's own.
	outcomeColors = []drawing.Color{
		drawing.ColorFromHex("2e9e5b"), drawing.ColorFromHex("e0a030"), drawing.ColorFromHex("d64545"), drawing.ColorFromHex("9aa3ad"),
	}
)

// maxRows is the most parts a chart lists: the Overview keeps its ten busiest and an "Other" bar, and one more.
const maxRows = 12

// DonutHeight and BarsHeight are the shown height a chart of n parts needs, so two charts in a row can be drawn alike.
func DonutHeight(n int) int { return max(250, 70+min(n, maxRows)*26) }

// BarsHeight is the height of a bar chart of n bars, with room for a subtitle when there is one.
func BarsHeight(n int, subtitle bool) int {
	extra := 0
	if subtitle {
		extra = 20
	}
	return max(250, 66+extra+min(n, maxRows)*34)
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
	r    chart.Renderer
	w, h float64
}

func newCanvas(w, h int, title string) (*canvas, error) {
	r, err := chart.PNG(w*chartScale, h*chartScale)
	if err != nil {
		return nil, fmt.Errorf("plgoverview: open canvas: %w", err)
	}
	font, err := chart.GetDefaultFont()
	if err != nil {
		return nil, fmt.Errorf("plgoverview: load font: %w", err)
	}
	r.SetFont(font)
	c := &canvas{r: r, w: float64(w), h: float64(h)}
	// The card: a rounded-looking border and a white fill.
	c.rect(0, 0, c.w, c.h, borderColor)
	c.rect(1, 1, c.w-2, c.h-2, cardColor)
	if title != "" {
		c.text(title, 18, 30, 15, titleColor, false)
	}
	return c, nil
}

func (c *canvas) s(v float64) float64 { return v * chartScale }

func (c *canvas) rect(x, y, w, h float64, col drawing.Color) {
	if w <= 0 || h <= 0 {
		return
	}
	c.r.SetFillColor(col)
	c.r.MoveTo(int(c.s(x)), int(c.s(y)))
	c.r.LineTo(int(c.s(x+w)), int(c.s(y)))
	c.r.LineTo(int(c.s(x+w)), int(c.s(y+h)))
	c.r.LineTo(int(c.s(x)), int(c.s(y+h)))
	c.r.Close()
	c.r.Fill()
}

// text draws s with its baseline at y; right aligns it to x instead of starting at x.
func (c *canvas) text(s string, x, y, size float64, col drawing.Color, right bool) {
	c.r.SetFontColor(col)
	c.r.SetFontSize(size * chartScale * 0.75)
	if right {
		x -= float64(c.r.MeasureText(s).Width()) / chartScale
	}
	c.r.Text(s, int(c.s(x)), int(c.s(y)))
}

// width is the shown width of s at size.
func (c *canvas) width(s string, size float64) float64 {
	c.r.SetFontSize(size * chartScale * 0.75)
	return float64(c.r.MeasureText(s).Width()) / chartScale
}

// fit cuts s with an ellipsis so it is at most max shown pixels wide.
func (c *canvas) fit(s string, size, max float64) string {
	if c.width(s, size) <= max {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		if cut := string(runes) + "…"; c.width(cut, size) <= max {
			return cut
		}
	}
	return "…"
}

// polygon fills the closed path through the points (shown pixels).
func (c *canvas) polygon(col drawing.Color, pts [][2]float64) {
	if len(pts) < 3 {
		return
	}
	c.r.SetFillColor(col)
	c.r.MoveTo(int(c.s(pts[0][0])), int(c.s(pts[0][1])))
	for _, p := range pts[1:] {
		c.r.LineTo(int(c.s(p[0])), int(c.s(p[1])))
	}
	c.r.Close()
	c.r.Fill()
}

func (c *canvas) png() ([]byte, error) {
	var buf bytes.Buffer
	if err := c.r.Save(&buf); err != nil {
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
	c.text("Nothing to show for the period.", 18, c.h/2+6, 13, mutedColor, false)
}

// Donut draws the parts as a ring with the legend beside it: colour, label, count and share.
func Donut(title string, parts []Slice, height int) ([]byte, error) {
	const w = ChartWidth
	rows := min(len(parts), maxRows)
	h := max(height, DonutHeight(len(parts)))
	c, err := newCanvas(w, h, title)
	if err != nil {
		return nil, err
	}
	sum := total(parts)
	if sum == 0 {
		c.empty()
		return c.png()
	}
	cx, cy, outer, inner := 112.0, float64(h)/2+14, 80.0, 48.0
	angle := -math.Pi / 2
	for i, p := range parts {
		if p.Count <= 0 {
			continue
		}
		sweep := 2 * math.Pi * float64(p.Count) / float64(sum)
		steps := int(math.Max(2, math.Ceil(sweep/0.05)))
		var pts [][2]float64
		for s := 0; s <= steps; s++ {
			a := angle + sweep*float64(s)/float64(steps)
			pts = append(pts, [2]float64{cx + outer*math.Cos(a), cy + outer*math.Sin(a)})
		}
		for s := steps; s >= 0; s-- {
			a := angle + sweep*float64(s)/float64(steps)
			pts = append(pts, [2]float64{cx + inner*math.Cos(a), cy + inner*math.Sin(a)})
		}
		c.polygon(palette[i%len(palette)], pts)
		angle += sweep
	}
	// The total sits in the ring's middle, centred on its own width.
	label := fmt.Sprintf("%d", sum)
	c.text(label, cx-c.width(label, 18)/2, cy+6, 18, titleColor, false)

	x0, y0 := 232.0, 60.0
	for i, p := range parts {
		if i >= rows {
			break
		}
		y := y0 + float64(i)*26
		c.rect(x0, y-10, 12, 12, palette[i%len(palette)])
		share := fmt.Sprintf("%d (%d%%)", p.Count, int(math.Round(100*float64(p.Count)/float64(sum))))
		right := float64(w) - 16
		room := right - c.width(share, 12) - 12 - (x0 + 20)
		c.text(c.fit(p.Label, 12, room), x0+20, y, 12, textColor, false)
		c.text(share, right, y, 12, titleColor, true)
	}
	return c.png()
}

// Bars draws horizontal bars, the largest filling the track, with the count at the end of each.
func Bars(title, subtitle string, parts []Slice, height int) ([]byte, error) {
	const w = ChartWidth
	rows := min(len(parts), maxRows)
	h := max(height, BarsHeight(len(parts), subtitle != ""))
	c, err := newCanvas(w, h, title)
	if err != nil {
		return nil, err
	}
	top := 56.0
	if subtitle != "" {
		c.text(subtitle, 18, 50, 12, mutedColor, false)
		top = 76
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
	labelW, x0 := 150.0, 18.0
	trackX := x0 + labelW + 8
	trackW := float64(w) - trackX - 56
	for i, p := range parts {
		if i >= rows {
			break
		}
		y := top + float64(i)*34
		c.text(c.fit(p.Label, 12, labelW), x0, y+13, 12, textColor, false)
		c.rect(trackX, y, trackW, 18, trackColor)
		c.rect(trackX, y, math.Max(3, trackW*float64(p.Count)/float64(largest)), 18, palette[0])
		c.text(fmt.Sprintf("%d", p.Count), float64(w)-16, y+14, 12, titleColor, true)
	}
	return c.png()
}

// Trend draws one column per day with its count above it.
func Trend(title string, days []Slice) ([]byte, error) {
	const w, h = ChartWidth * 2, 280
	c, err := newCanvas(w, h, title)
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
	left, right, top, bottom := 28.0, 28.0, 64.0, 232.0
	plotW := float64(w) - left - right
	slot := plotW / float64(len(days))
	barW := math.Min(46, slot*0.6)
	// Faint guide at the top of the tallest column.
	c.rect(left, top-6, plotW, 1, trackColor)
	c.rect(left, bottom, plotW, 1, borderColor)
	for i, d := range days {
		x := left + slot*float64(i) + (slot-barW)/2
		height := (bottom - top) * float64(d.Count) / float64(largest)
		if d.Count > 0 {
			c.rect(x, bottom-height, barW, height, palette[0])
		}
		centre := x + barW/2
		count := fmt.Sprintf("%d", d.Count)
		c.text(count, centre-c.width(count, 12)/2, bottom-height-6, 12, titleColor, false)
		// The day as MM-DD, so a week of them fits under its column.
		day := d.Label
		if len(day) >= 10 {
			day = day[5:10]
		}
		c.text(day, centre-c.width(day, 11)/2, bottom+20, 11, mutedColor, false)
	}
	return c.png()
}

// Stacked draws one bar per row split into the four outcomes, with a legend under the title.
func Stacked(title string, rows []StackRow) ([]byte, error) {
	const w = ChartWidth * 2
	n := min(len(rows), maxRows)
	h := max(250, 100+n*34)
	c, err := newCanvas(w, h, title)
	if err != nil {
		return nil, err
	}
	names := [4]string{"Eligible", "Monitor", "Excluded", "Not assessed"}
	lx := 18.0
	for i, name := range names {
		c.rect(lx, 44, 11, 11, outcomeColors[i])
		c.text(name, lx+17, 54, 12, textColor, false)
		lx += 17 + c.width(name, 12) + 22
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
	labelW, x0 := 220.0, 18.0
	trackX := x0 + labelW + 8
	trackW := float64(w) - trackX - 56
	for i, r := range rows {
		if i >= n {
			break
		}
		y := 74 + float64(i)*34
		c.text(c.fit(r.Label, 12, labelW), x0, y+13, 12, textColor, false)
		c.rect(trackX, y, trackW, 18, trackColor)
		sum := r.Parts[0] + r.Parts[1] + r.Parts[2] + r.Parts[3]
		x := trackX
		for k, v := range r.Parts {
			part := trackW * float64(v) / float64(largest)
			c.rect(x, y, part, 18, outcomeColors[k])
			x += part
		}
		c.text(fmt.Sprintf("%d", sum), float64(w)-16, y+14, 12, titleColor, true)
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
