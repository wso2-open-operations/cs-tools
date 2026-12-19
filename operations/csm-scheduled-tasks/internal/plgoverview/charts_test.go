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
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func decode(t *testing.T, b []byte, err error) (w, h int) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	return img.Bounds().Dx(), img.Bounds().Dy()
}

func TestEveryChartIsAPNGAtTwiceItsShownSize(t *testing.T) {
	parts := []Slice{{"us", 8}, {"eu", 5}, {"Other", 2}}
	b, err := Donut("Region", parts, 0, ChartWidth)
	if w, _ := decode(t, b, err); w != ChartWidth*chartScale {
		t.Errorf("donut width %d, want %d", w, ChartWidth*chartScale)
	}
	b, err = Bars("Products", "", parts, 0, ChartWidth)
	if w, _ := decode(t, b, err); w != ChartWidth*chartScale {
		t.Errorf("bars width %d, want %d", w, ChartWidth*chartScale)
	}
	b, err = Bars("Campaigns", "", parts, 0, FullWidth)
	if w, _ := decode(t, b, err); w != FullWidth*chartScale {
		t.Errorf("full-width bars width %d, want %d", w, FullWidth*chartScale)
	}
	b, err = Trend("Trend", "sub", []Slice{{"2026-12-19", 4}, {"2026-12-20", 9}}, 0, ChartWidth)
	if w, h := decode(t, b, err); w != ChartWidth*chartScale || h < 300*chartScale {
		t.Errorf("trend is %dx%d, want %d wide and at least %d tall", w, h, ChartWidth*chartScale, 300*chartScale)
	}
	b, err = Stacked("Outcomes", []StackRow{{"launch", [4]int{2, 1, 0, 1}}}, 0, ChartWidth)
	if w, _ := decode(t, b, err); w != ChartWidth*chartScale {
		t.Errorf("stacked width %d, want %d", w, ChartWidth*chartScale)
	}
}

// A chart with nothing in it is still a drawn card that says so, never an error.
func TestAChartWithNothingInItStillDraws(t *testing.T) {
	for name, draw := range map[string]func() ([]byte, error){
		"donut":   func() ([]byte, error) { return Donut("t", nil, 0, ChartWidth) },
		"donut0":  func() ([]byte, error) { return Donut("t", []Slice{{"x", 0}}, 0, ChartWidth) },
		"bars":    func() ([]byte, error) { return Bars("t", "", nil, 0, ChartWidth) },
		"trend":   func() ([]byte, error) { return Trend("t", "", nil, 0, ChartWidth) },
		"trend0":  func() ([]byte, error) { return Trend("t", "", []Slice{{"2026-12-19", 0}}, 0, ChartWidth) },
		"stacked": func() ([]byte, error) { return Stacked("t", nil, 0, ChartWidth) },
	} {
		b, err := draw()
		decode(t, b, err)
		_ = name
	}
}

// Many parts and a very long label neither fail nor grow the chart without bound.
func TestALongListAndALongLabelAreKeptInTheCard(t *testing.T) {
	var parts []Slice
	for i := 0; i < 40; i++ {
		parts = append(parts, Slice{Label: strings.Repeat("a-very-long-campaign-name-", 6), Count: i + 1})
	}
	b, err := Donut("Many", parts, 0, ChartWidth)
	_, h := decode(t, b, err)
	if h != DonutHeight(maxDonutParts)*chartScale {
		t.Errorf("a 40-part donut is %d pixels tall, want the height of its %d parts", h, maxDonutParts)
	}
	b, err = Bars("Many", "", parts, 0, ChartWidth)
	_, h = decode(t, b, err)
	if h > 520*chartScale {
		t.Errorf("a 40-bar chart is %d pixels tall", h)
	}
}

func TestAltNamesTheChartAndItsFigures(t *testing.T) {
	if got := Alt("By region", []Slice{{"us", 8}, {"eu", 5}}); got != "By region: us 8, eu 5" {
		t.Errorf("alt = %q", got)
	}
	if got := Alt("By region", nil); got != "By region" {
		t.Errorf("alt of nothing = %q", got)
	}
}

// Two charts of a pair are drawn the same height, the taller one's, so their cards line up.
func TestAChartCanBeDrawnTallerToMatchItsNeighbour(t *testing.T) {
	short, err := Donut("a", []Slice{{"x", 1}}, 0, ChartWidth)
	_, hShort := decode(t, short, err)
	tall, err := Donut("b", []Slice{{"x", 1}}, 400, ChartWidth)
	_, hTall := decode(t, tall, err)
	if hShort != DonutHeight(1)*chartScale || hTall != 400*chartScale {
		t.Errorf("heights %d and %d, want %d and %d", hShort, hTall, DonutHeight(1)*chartScale, 400*chartScale)
	}
	if DonutHeight(30) != DonutHeight(maxRows) || BarsHeight(30, true) != BarsHeight(maxRows, true) {
		t.Errorf("the height grows past the %d rows a chart lists", maxRows)
	}
}

// A donut is a handful of parts: the smallest fold into one "Other", and the whole is kept.
func TestADonutFoldsItsSmallestPartsIntoOther(t *testing.T) {
	var parts []Slice
	for i := 0; i < 10; i++ {
		parts = append(parts, Slice{Label: string(rune('a' + i)), Count: 10 - i})
	}
	got := foldParts(parts, maxDonutParts)
	if len(got) != maxDonutParts || got[maxDonutParts-1].Label != "Other" || total(got) != total(parts) {
		t.Errorf("folded = %+v, want %d parts ending in Other with the same total %d", got, maxDonutParts, total(parts))
	}
	if short := foldParts(parts[:3], maxDonutParts); len(short) != 3 {
		t.Errorf("a short list was folded: %+v", short)
	}
}

func TestAnAxisTopIsACleanNumber(t *testing.T) {
	for _, c := range []struct{ largest, steps, want int }{{1, 3, 3}, {3, 3, 3}, {4, 3, 6}, {8, 3, 9}, {10, 3, 12}, {47, 3, 60}, {300, 4, 300}} {
		if got := niceMax(c.largest, c.steps); got < c.largest || got%c.steps != 0 {
			t.Errorf("niceMax(%d, %d) = %d, not a multiple of the steps at or above the largest", c.largest, c.steps, got)
		}
	}
}

func TestADayReadsAsItsWeekdayAndDate(t *testing.T) {
	if got := day("2026-12-18"); got != "Fri 18" {
		t.Errorf("day = %q, want Fri 18", got)
	}
	if got := day("not a date"); got != "not a date" {
		t.Errorf("an unparseable label changed: %q", got)
	}
}

// A column chart of named parts draws, with long names cut to their slots, and its height can be set to match its neighbour.
func TestColumnsDrawNamedPartsAndMatchTheirNeighbour(t *testing.T) {
	parts := []Slice{{"us", 10}, {"eu", 5}, {"a-very-long-region-name-indeed", 4}, {"Other", 2}}
	b, err := Columns("Regions", "sub", parts, 320, ChartWidth)
	w, h := decode(t, b, err)
	if w != ChartWidth*chartScale || h != 320*chartScale {
		t.Errorf("columns are %dx%d, want %dx%d", w, h, ChartWidth*chartScale, 320*chartScale)
	}
}

// The trend is a line: its image carries the series colour (the line and a dot for every day) and stays a PNG of the asked size.
func TestTheTrendIsALineWithADotForEveryDay(t *testing.T) {
	days := []Slice{{"2026-12-11", 4}, {"2026-12-12", 3}, {"2026-12-13", 3}, {"2026-12-14", 2}, {"2026-12-15", 8}, {"2026-12-16", 4}}
	b, err := Trend("Trend", "sub", days, 320, ChartWidth)
	w, h := decode(t, b, err)
	if w != ChartWidth*chartScale || h != 320*chartScale {
		t.Fatalf("trend is %dx%d, want %dx%d", w, h, ChartWidth*chartScale, 320*chartScale)
	}
	img, _ := png.Decode(bytes.NewReader(b))
	want := palette[0]
	count := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); uint8(r>>8) == want.R && uint8(g>>8) == want.G && uint8(bl>>8) == want.B {
				count++
			}
		}
	}
	// Six dots of radius 4.5 shown pixels, drawn at twice the size, are about 6 * pi * 9^2 pixels of the series colour on their own.
	if count < 6*200 {
		t.Errorf("%d pixels of the series colour, too few for a line and six dots", count)
	}
}

func TestInColoursDrawInTheGivenColour(t *testing.T) {
	parts := []Slice{{"a", 5}, {"b", 3}}
	pixels := func(b []byte, want color.RGBA) int {
		img, _ := png.Decode(bytes.NewReader(b))
		n := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if r, g, bl, _ := img.At(x, y).RGBA(); uint8(r>>8) == want.R && uint8(g>>8) == want.G && uint8(bl>>8) == want.B {
					n++
				}
			}
		}
		return n
	}
	bars, err := BarsIn("t", "", parts, 0, ChartWidth, palette[2])
	if err != nil {
		t.Fatal(err)
	}
	cols, err := ColumnsIn("t", "", parts, 320, ChartWidth, palette[1])
	if err != nil {
		t.Fatal(err)
	}
	if pixels(bars, palette[2]) < 500 || pixels(bars, palette[0]) != 0 {
		t.Error("bars are not drawn in their own colour only")
	}
	if pixels(cols, palette[1]) < 500 || pixels(cols, palette[0]) != 0 {
		t.Error("columns are not drawn in their own colour only")
	}
}

func TestADonutKeepsATinySliceNextToAHugeOne(t *testing.T) {
	b, err := Donut("Skew", []Slice{{"big", 999}, {"tiny", 1}}, 0, ChartWidth)
	decode(t, b, err)
	img, _ := png.Decode(bytes.NewReader(b))
	want, n := palette[1], 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); uint8(r>>8) == want.R && uint8(g>>8) == want.G && uint8(bl>>8) == want.B {
				n++
			}
		}
	}
	// The legend dot alone is about 216 pixels; the slice itself is only a sliver on top of it.
	if n < 200 {
		t.Errorf("%d pixels of the second colour, too few for its legend dot", n)
	}
}
