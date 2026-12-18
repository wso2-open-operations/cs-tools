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
	b, err := Donut("Region", parts, 0)
	if w, _ := decode(t, b, err); w != ThirdWidth*chartScale {
		t.Errorf("donut width %d, want %d", w, ThirdWidth*chartScale)
	}
	b, err = Bars("Products", "", parts, 0, ChartWidth)
	if w, _ := decode(t, b, err); w != ChartWidth*chartScale {
		t.Errorf("bars width %d, want %d", w, ChartWidth*chartScale)
	}
	b, err = Bars("Campaigns", "", parts, 0, FullWidth)
	if w, _ := decode(t, b, err); w != FullWidth*chartScale {
		t.Errorf("full-width bars width %d, want %d", w, FullWidth*chartScale)
	}
	b, err = Trend("Trend", "sub", []Slice{{"2026-12-19", 4}, {"2026-12-20", 9}})
	if w, _ := decode(t, b, err); w != FullWidth*chartScale {
		t.Errorf("trend width %d, want the full width %d", w, FullWidth*chartScale)
	}
	b, err = Stacked("Outcomes", []StackRow{{"launch", [4]int{2, 1, 0, 1}}}, 0, ChartWidth)
	if w, _ := decode(t, b, err); w != ChartWidth*chartScale {
		t.Errorf("stacked width %d, want %d", w, ChartWidth*chartScale)
	}
}

// A chart with nothing in it is still a drawn card that says so, never an error.
func TestAChartWithNothingInItStillDraws(t *testing.T) {
	for name, draw := range map[string]func() ([]byte, error){
		"donut":   func() ([]byte, error) { return Donut("t", nil, 0) },
		"donut0":  func() ([]byte, error) { return Donut("t", []Slice{{"x", 0}}, 0) },
		"bars":    func() ([]byte, error) { return Bars("t", "", nil, 0, ChartWidth) },
		"trend":   func() ([]byte, error) { return Trend("t", "", nil) },
		"trend0":  func() ([]byte, error) { return Trend("t", "", []Slice{{"2026-12-19", 0}}) },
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
	b, err := Donut("Many", parts, 0)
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
	short, err := Donut("a", []Slice{{"x", 1}}, 0)
	_, hShort := decode(t, short, err)
	tall, err := Donut("b", []Slice{{"x", 1}}, 400)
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
