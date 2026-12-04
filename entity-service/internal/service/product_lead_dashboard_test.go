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

package service

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

var leadMaps = []domain.ProductDiscussionDashboardMapping{
	dashMap("API Manager", "org", "apim", "product/apim", true, nil),
	dashMap("Choreo", "org", "choreo", "product/choreo", true, nil),
	dashMap("Retired", "org", "retired", "product/retired", false, nil),
}

func leadPolicy(tier, target string, hours float64) domain.ProductLeadPolicy {
	return domain.ProductLeadPolicy{
		Name: "PD " + tier + " " + target, Target: target, DurationSeconds: hours * 3600, Schedule: "CS 24x7",
		StartCondition: "priority=" + tier + "^stateNOT INRESOLVED,CLOSED",
	}
}

// leadPolicies are today's policies: P0 acknowledgement only, P1-P3 both clocks; extra rows
// are added to them (a new tier needs nothing else).
func leadPolicies(extra ...domain.ProductLeadPolicy) []domain.ProductLeadPolicy {
	out := []domain.ProductLeadPolicy{leadPolicy("P0", "RESPONSE", 1)}
	for _, t := range []string{"P1", "P2", "P3"} {
		out = append(out, leadPolicy(t, "RESPONSE", 8), leadPolicy(t, "RESOLUTION", 24))
	}
	return append(out, extra...)
}

var leadStatuses = []domain.ProductLeadStatus{
	{RawStatus: "Open", NormalizedStatus: "OPEN", WaitsOn: "PRODUCT_TEAM"},
	{RawStatus: "WOC", NormalizedStatus: "WAITING_ON_CS", WaitsOn: "CS"},
}

// leadClockOf is a clock in the given bucket at dashNow (budget 8h).
func leadClockOf(bucket string) *domain.ProductDiscussionClock {
	h := func(n float64) time.Time { return dashNow.Add(-time.Duration(n * float64(time.Hour))) }
	switch bucket {
	case domain.ProductLeadBucketViolated:
		return dashClock("IN_PROGRESS", h(10), nil, 8, false)
	case domain.ProductLeadBucketAtRisk:
		return dashClock("IN_PROGRESS", h(7), nil, 8, false)
	case domain.ProductLeadBucketOnTrack:
		return dashClock("IN_PROGRESS", h(1), nil, 8, false)
	case domain.ProductLeadBucketPaused:
		c := dashClock("PAUSED", h(3), nil, 8, false)
		c.PausedOn = tp(h(2))
		return c
	case domain.ProductLeadBucketFinished:
		return dashClock("ACHIEVED", h(3), tp(h(2)), 8, false)
	}
	return nil
}

func leadRow(n int, priority string, ack, res *domain.ProductDiscussionClock) domain.ProductDiscussionDashboardRow {
	r := dashRow(n)
	if priority != "" {
		r.Priority = sp(priority)
	}
	r.ResponseClock, r.Clock = ack, res
	return r
}

func leadModelFor(rows []domain.ProductDiscussionDashboardRow, extra ...domain.ProductLeadPolicy) *leadModel {
	return newLeadModel(rows, leadMaps, leadPolicies(extra...), leadStatuses, dashNow, dashLoc)
}

func mustFilter(t *testing.T, m *leadModel, products, priorities []string) leadFilter {
	t.Helper()
	f, err := m.newFilter(products, priorities)
	if err != nil {
		t.Fatalf("newFilter(%v, %v): %v", products, priorities, err)
	}
	return f
}

func leadItemsQuery(f leadFilter, mod func(*leadItemQuery)) leadItemQuery {
	q := leadItemQuery{Filter: f, Sort: leadSortSLAPercentage, Order: "desc", Limit: 100}
	if mod != nil {
		mod(&q)
	}
	return q
}

func leadCountOf(c domain.ProductLeadSlaCounts, bucket string) int {
	switch bucket {
	case domain.ProductLeadBucketViolated:
		return c.Violated
	case domain.ProductLeadBucketAtRisk:
		return c.AtRisk
	case domain.ProductLeadBucketOnTrack:
		return c.OnTrack
	case domain.ProductLeadBucketPaused:
		return c.Paused
	case domain.ProductLeadBucketFinished:
		return c.Finished
	}
	return c.None
}

func leadSumOf(c domain.ProductLeadSlaCounts) int {
	return c.Violated + c.AtRisk + c.OnTrack + c.Paused + c.Finished + c.None
}

func TestLeadEveryBucketOnEachClock(t *testing.T) {
	for _, clock := range []string{LeadClockAcknowledgement, LeadClockResolution} {
		for _, bucket := range leadSLABuckets {
			t.Run(clock+"/"+bucket, func(t *testing.T) {
				c := leadClockOf(bucket)
				var ack, res *domain.ProductDiscussionClock
				if clock == LeadClockAcknowledgement {
					ack = c
				} else {
					res = c
				}
				m := leadModelFor([]domain.ProductDiscussionDashboardRow{leadRow(1, "P1", ack, res)})
				if got := m.issues[0].clock(clock).bucket; got != bucket {
					t.Fatalf("%s bucket = %q, want %q", clock, got, bucket)
				}
				// The other clock has none, so it is none.
				other := LeadClockAcknowledgement
				if clock == LeadClockAcknowledgement {
					other = LeadClockResolution
				}
				if got := m.issues[0].clock(other).bucket; got != domain.ProductLeadBucketNone {
					t.Fatalf("%s bucket = %q, want none", other, got)
				}
				ov := m.overview(mustFilter(t, m, nil, nil), nil)
				byClock := ov.ByPriority[1].Sla // P1
				counts := byClock.Acknowledgement
				if clock == LeadClockResolution {
					counts = byClock.Resolution
				}
				if leadCountOf(counts, bucket) != 1 || leadSumOf(counts) != 1 {
					t.Fatalf("byPriority P1 %s counts = %+v, want exactly one %s", clock, counts, bucket)
				}
			})
		}
	}
}

func TestLeadBreachedFinishedClockIsFinishedNotViolated(t *testing.T) {
	c := dashClock("COMPLETED", dashNow.Add(-10*time.Hour), tp(dashNow.Add(-1*time.Hour)), 8, true)
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{leadRow(1, "P1", nil, c)})
	if got := m.issues[0].res; got.bucket != domain.ProductLeadBucketFinished || got.sla.State != domain.ProductDiscussionSLABreached {
		t.Fatalf("breached finished clock = %+v, want bucket finished with state BREACHED", got)
	}
	if m.issues[0].attention {
		t.Error("a finished clock must not make the discussion an attention item")
	}
}

func TestLeadBucketsPartitionTheOpenSet(t *testing.T) {
	var rows []domain.ProductDiscussionDashboardRow
	n := 0
	for _, a := range leadSLABuckets {
		for _, r := range leadSLABuckets {
			n++
			rows = append(rows, leadRow(n, []string{"P1", "P2", "P0", "", "P9"}[n%5], leadClockOf(a), leadClockOf(r)))
		}
	}
	closed := leadRow(99, "P1", leadClockOf("violated"), leadClockOf("violated"))
	closed.GitHubState = "CLOSED"
	rows = append(rows, closed)
	m := leadModelFor(rows)
	ov := m.overview(mustFilter(t, m, nil, nil), nil)
	if ov.Open != len(leadSLABuckets)*len(leadSLABuckets) {
		t.Fatalf("open = %d, want 36 (the closed one is not open)", ov.Open)
	}
	var ackSum, resSum, prioSum int
	for _, p := range ov.ByPriority {
		ackSum += leadSumOf(p.Sla.Acknowledgement)
		resSum += leadSumOf(p.Sla.Resolution)
		prioSum += p.Open
		if leadSumOf(p.Sla.Acknowledgement) != p.Open || leadSumOf(p.Sla.Resolution) != p.Open {
			t.Errorf("priority %v: buckets %+v / %+v do not add up to open %d", p.Priority, p.Sla.Acknowledgement, p.Sla.Resolution, p.Open)
		}
	}
	if ackSum != ov.Open || resSum != ov.Open || prioSum != ov.Open {
		t.Errorf("sums ack %d res %d priority %d, want %d", ackSum, resSum, prioSum, ov.Open)
	}
	var prodOpen int
	for _, p := range ov.ByProduct {
		prodOpen += p.Open
		if leadSumOf(p.Sla.Acknowledgement) != p.Open || leadSumOf(p.Sla.Resolution) != p.Open {
			t.Errorf("product %v: buckets do not add up to open %d", p.ProductName, p.Open)
		}
	}
	if prodOpen != ov.Open {
		t.Errorf("byProduct open sums to %d, want %d", prodOpen, ov.Open)
	}
}

func TestLeadP0AndNoPriorityAndUnknownPriority(t *testing.T) {
	p0 := leadRow(1, "P0", leadClockOf("violated"), nil)
	none := leadRow(2, "", nil, nil)
	unknown := leadRow(3, "P4", leadClockOf("onTrack"), leadClockOf("onTrack")) // a clock, but no policy names P4
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{p0, none, unknown})
	if p := m.issues[0].priority; p == nil || *p != "P0" || m.issues[0].res.bucket != domain.ProductLeadBucketNone || m.issues[0].ack.bucket != domain.ProductLeadBucketViolated {
		t.Errorf("P0 row = %+v", m.issues[0])
	}
	if m.issues[1].priority != nil || m.issues[2].priority != nil {
		t.Errorf("a missing priority and one without a policy must be null, got %v and %v", m.issues[1].priority, m.issues[2].priority)
	}
	ov := m.overview(mustFilter(t, m, nil, nil), nil)
	if len(ov.ByPriority) != 5 || ov.ByPriority[0].Priority == nil || *ov.ByPriority[0].Priority != "P0" || ov.ByPriority[4].Priority != nil {
		t.Fatalf("byPriority = %+v, want P0..P3 then null", ov.ByPriority)
	}
	if ov.ByPriority[0].Sla.Resolution.None != 1 || ov.ByPriority[0].Sla.Acknowledgement.Violated != 1 || ov.ByPriority[4].Open != 2 {
		t.Errorf("byPriority P0 / null = %+v / %+v", ov.ByPriority[0], ov.ByPriority[4])
	}
	if o := ov.Options.Priorities[0]; o.Priority != "P0" || o.Acknowledgement == nil || o.Acknowledgement.BudgetSeconds != 3600 || o.Resolution != nil {
		t.Errorf("option P0 = %+v, want an acknowledgement budget and no resolution", o)
	}
}

func TestLeadNewTierNeedsOnlyPolicyRows(t *testing.T) {
	rows := []domain.ProductDiscussionDashboardRow{
		leadRow(1, "P4", leadClockOf("violated"), leadClockOf("atRisk")),
		leadRow(2, "P1", leadClockOf("onTrack"), nil),
	}
	rows[0].OpenedOn = dashNow.Add(-24 * time.Hour)
	extra := []domain.ProductLeadPolicy{leadPolicy("P4", "RESPONSE", 4), leadPolicy("P4", "RESOLUTION", 96)}
	m := leadModelFor(rows, extra...)
	ov := m.overview(mustFilter(t, m, nil, []string{"P4"}), nil)
	if ov.Open != 1 || ov.Hero.Violated.Acknowledgement.N != 1 || ov.Hero.AtRisk.Resolution.N != 1 {
		t.Errorf("P4 filter: open %d, hero %+v", ov.Open, ov.Hero)
	}
	ov = m.overview(mustFilter(t, m, nil, nil), nil)

	last := ov.Options.Priorities[len(ov.Options.Priorities)-1]
	if last.Priority != "P4" || last.Acknowledgement == nil || last.Acknowledgement.BudgetSeconds != 4*3600 || last.Resolution == nil || last.Resolution.BudgetSeconds != 96*3600 {
		t.Errorf("options.priorities last = %+v, want P4 with both budgets", last)
	}
	if len(ov.ByPriority) != 6 || ov.ByPriority[4].Priority == nil || *ov.ByPriority[4].Priority != "P4" || ov.ByPriority[4].Open != 1 || ov.ByPriority[4].Sla.Acknowledgement.Violated != 1 {
		t.Errorf("byPriority = %+v, want P4 at index 4 with the discussion", ov.ByPriority)
	}
	for _, v := range ov.Volume {
		for _, w := range v.Weeks {
			if len(w.ByPriority) != 6 || w.ByPriority[4].Priority == nil || *w.ByPriority[4].Priority != "P4" {
				t.Fatalf("volume week byPriority = %+v, want P4 at index 4", w.ByPriority)
			}
		}
	}
	var withP4 int
	for _, v := range ov.Volume {
		for _, w := range v.Weeks {
			withP4 += w.ByPriority[4].N
		}
	}
	if withP4 != 1 {
		t.Errorf("volume counts %d P4 openings, want 1", withP4)
	}
	ts := m.timeseries(mustFilter(t, m, nil, nil), 7, "violated", "priority", LeadClockAcknowledgement, nil)
	var keys []string
	for _, s := range ts.Series {
		keys = append(keys, s.Key)
		if s.Key == "P4" && s.Points[6] != 1 {
			t.Errorf("series P4 today = %d, want 1", s.Points[6])
		}
	}
	if !reflect.DeepEqual(keys, []string{"P0", "P1", "P2", "P3", "P4", "none"}) {
		t.Errorf("series keys = %v", keys)
	}
}

func TestLeadTiersAreInNaturalOrder(t *testing.T) {
	var pol []domain.ProductLeadPolicy
	for _, k := range []string{"P10", "P2", "P1", "P20", "Critical"} {
		pol = append(pol, leadPolicy(k, "RESPONSE", 1))
	}
	got := []string{}
	for _, tier := range leadTiersFromPolicies(pol) {
		got = append(got, tier.Key)
	}
	if want := []string{"Critical", "P1", "P2", "P10", "P20"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tiers = %v, want %v", got, want)
	}
}

func TestLeadTierTermsComeFromTheConditionParser(t *testing.T) {
	// A priority term inside a longer condition, an OR run and a second group are all tiers; a
	// state term that merely contains the text is not.
	pol := []domain.ProductLeadPolicy{
		{Name: "a", Target: "RESPONSE", DurationSeconds: 60, StartCondition: "stateNOT INRESOLVED,CLOSED^priority=P7^acknowledgedISEMPTY"},
		{Name: "b", Target: "RESOLUTION", DurationSeconds: 60, StartCondition: "priority=P8^NQpriority=P9"},
		{Name: "c", Target: "RESOLUTION", DurationSeconds: 60, StartCondition: "priorityINP5,P6"},
		{Name: "d", Target: "RESOLUTION", DurationSeconds: 60, StartCondition: ""},
	}
	got := []string{}
	for _, tier := range leadTiersFromPolicies(pol) {
		got = append(got, tier.Key)
	}
	if want := []string{"P7", "P8", "P9"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tiers = %v, want %v", got, want)
	}
}

func TestLeadFilterExclusions(t *testing.T) {
	apimP1 := leadRow(1, "P1", leadClockOf("violated"), leadClockOf("violated"))
	apimP2 := leadRow(2, "P2", leadClockOf("atRisk"), nil)
	choreoP1 := leadRow(3, "P1", leadClockOf("violated"), leadClockOf("onTrack"))
	choreoP1.Repository = "choreo"
	choreoNone := leadRow(4, "", nil, nil)
	choreoNone.Repository = "choreo"
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{apimP1, apimP2, choreoP1, choreoNone})

	// An inactive product with no discussion is not listed (Retired); one with a discussion is.
	// products=API Manager: hero, open and byPriority narrow; byProduct, volume and options do not.
	ov := m.overview(mustFilter(t, m, []string{"api manager"}, nil), nil)
	if ov.Open != 2 || ov.Hero.Violated.Acknowledgement.N != 1 {
		t.Errorf("products filter: open %d, violated ack %d, want 2 and 1", ov.Open, ov.Hero.Violated.Acknowledgement.N)
	}
	if len(ov.ByProduct) != 2 || len(ov.Volume) != 2 || len(ov.Options.Products) != 2 {
		t.Errorf("products filter must not narrow byProduct/volume/options: %d %d %d", len(ov.ByProduct), len(ov.Volume), len(ov.Options.Products))
	}
	if ov.ByProduct[0].Open != 2 || ov.ByProduct[1].Open != 2 {
		t.Errorf("byProduct open = %d, %d, want 2 and 2 (the other product is still listed)", ov.ByProduct[0].Open, ov.ByProduct[1].Open)
	}
	sumPrio := 0
	for _, p := range ov.ByPriority {
		sumPrio += p.Open
	}
	if sumPrio != 2 {
		t.Errorf("byPriority open sums to %d under the products filter, want 2", sumPrio)
	}

	// priorities=P1: hero, open, byProduct and volume narrow; byPriority and options do not.
	ov = m.overview(mustFilter(t, m, nil, []string{"P1"}), nil)
	if ov.Open != 2 || ov.Hero.Violated.Acknowledgement.N != 2 {
		t.Errorf("priorities filter: open %d, violated ack %d, want 2 and 2", ov.Open, ov.Hero.Violated.Acknowledgement.N)
	}
	if ov.ByProduct[0].Open != 1 || ov.ByProduct[1].Open != 1 {
		t.Errorf("byProduct under priorities=P1 = %d, %d, want 1 and 1", ov.ByProduct[0].Open, ov.ByProduct[1].Open)
	}
	vol := 0
	for _, v := range ov.Volume {
		vol += v.Total
	}
	if vol != 2 {
		t.Errorf("volume total under priorities=P1 = %d, want 2", vol)
	}
	if ov.ByPriority[1].Open != 2 || ov.ByPriority[2].Open != 1 || ov.ByPriority[4].Open != 1 {
		t.Errorf("byPriority must ignore the priorities filter: %+v", ov.ByPriority)
	}
	if len(ov.Options.Priorities) != 4 {
		t.Errorf("options.priorities = %d, want 4", len(ov.Options.Priorities))
	}

	// priorities=none selects the untracked ones.
	ov = m.overview(mustFilter(t, m, nil, []string{"none"}), nil)
	if ov.Open != 1 {
		t.Errorf("priorities=none: open %d, want 1", ov.Open)
	}
	if got := ov.Filters; !reflect.DeepEqual(got, domain.ProductLeadFilters{Products: []string{}, Priorities: []string{"none"}}) {
		t.Errorf("filters echo = %+v", got)
	}
}

func TestLeadFilterValidation(t *testing.T) {
	r := leadRow(1, "P1", nil, nil)
	r.Owner, r.Repository = "Other-Org", "Lonely"
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{r})
	for _, c := range []struct {
		products, priorities []string
		ok                   bool
	}{
		{[]string{"API Manager"}, nil, true},
		{[]string{"api manager", "Choreo"}, []string{"P1", "none"}, true},
		{[]string{"Unmapped:other-org/lonely"}, nil, true},
		{[]string{"Unmapped:nope/nope"}, nil, false},
		{[]string{"Unmapped:org/apim"}, nil, false}, // mapped, so not an unmapped repository
		{[]string{"Unmapped:"}, nil, false},
		{[]string{"No Such Product"}, nil, false},
		{nil, []string{"P4"}, false},
		{nil, []string{"p1"}, false},
	} {
		_, err := m.newFilter(c.products, c.priorities)
		if (err == nil) != c.ok {
			t.Errorf("newFilter(%v, %v) error = %v, want ok = %v", c.products, c.priorities, err, c.ok)
		}
	}
	// The unmapped repository is a product of its own, with a null name.
	ov := m.overview(mustFilter(t, m, []string{"Unmapped:Other-Org/Lonely"}, nil), nil)
	if ov.Open != 1 || ov.ByProduct[len(ov.ByProduct)-1].ProductName != nil {
		t.Errorf("unmapped filter: open %d, byProduct %+v", ov.Open, ov.ByProduct)
	}
}

func TestLeadSparkAndDeltaWithMissingDays(t *testing.T) {
	// Two open discussions violated on the resolution clock today.
	rows := []domain.ProductDiscussionDashboardRow{
		leadRow(1, "P1", nil, leadClockOf("violated")),
		leadRow(2, "P2", nil, leadClockOf("violated")),
	}
	rows[1].Repository = "choreo"
	m := leadModelFor(rows)
	snap := func(date, id string, prio *string, res string, side bool) domain.ProductLeadSnapshotRow {
		return domain.ProductLeadSnapshotRow{SnapshotDate: date, WorkItemID: id, Priority: prio, AcknowledgementBucket: "none", ResolutionBucket: res, OnProductSide: side}
	}
	snaps := []domain.ProductLeadSnapshotRow{
		snap("2026-11-17", "id-001", sp("P1"), "violated", true),
		snap("2026-11-15", "id-001", sp("P1"), "violated", true),
		snap("2026-11-15", "id-002", sp("P2"), "violated", false),
		snap("2026-11-15", "gone", sp("P1"), "violated", true), // no longer loaded: no product
		snap("2026-11-15", "id-002", sp("P2"), "onTrack", true),
		snap("2026-11-03", "id-001", sp("P1"), "violated", true),
		snap("2026-11-18", "id-001", sp("P1"), "violated", true), // today's own snapshot is ignored: today is live
	}
	ov := m.overview(mustFilter(t, m, nil, nil), snaps)
	st := ov.Hero.Violated.Resolution
	// Index 0 is 3 Nov, 12 is 15 Nov, 14 is 17 Nov, 15 is today.
	want := []int{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 0, 1, 2}
	if !reflect.DeepEqual(st.Spark, want) || st.N != 2 || st.Delta != 1 {
		t.Errorf("violated resolution = %+v, want spark %v n 2 delta 1", st, want)
	}
	if len(ov.Hero.Violated.Acknowledgement.Spark) != 16 || ov.Hero.Violated.Acknowledgement.N != 0 {
		t.Errorf("acknowledgement stat = %+v", ov.Hero.Violated.Acknowledgement)
	}
	if side := ov.Hero.ProductSide; side.N != 2 || side.Spark[12] != 3 || side.Spark[14] != 1 || side.Delta != 1 {
		t.Errorf("productSide = %+v", side)
	}

	// products filter: the discussion that is no longer loaded has no product and drops out;
	// the others resolve through the loaded rows.
	ov = m.overview(mustFilter(t, m, []string{"API Manager"}, nil), snaps)
	if got := ov.Hero.Violated.Resolution.Spark[12]; got != 1 {
		t.Errorf("spark[12] under products=API Manager = %d, want 1 (id-001 only)", got)
	}
	// priorities filter: P2's snapshot rows count only under P2.
	ov = m.overview(mustFilter(t, m, nil, []string{"P2"}), snaps)
	if got := ov.Hero.Violated.Resolution.Spark[12]; got != 1 {
		t.Errorf("spark[12] under priorities=P2 = %d, want 1", got)
	}
	// A stored priority that has no policy any more reads as untracked.
	ov = m.overview(mustFilter(t, m, nil, []string{"none"}), []domain.ProductLeadSnapshotRow{snap("2026-11-17", "id-001", sp("P9"), "violated", true)})
	if got := ov.Hero.Violated.Resolution.Spark[14]; got != 1 {
		t.Errorf("spark[14] for a retired priority under priorities=none = %d, want 1", got)
	}
	// With no snapshots at all every earlier day is 0 and delta = today.
	ov = m.overview(mustFilter(t, m, nil, nil), nil)
	if st := ov.Hero.Violated.Resolution; st.N != 2 || st.Delta != 2 || st.Spark[0] != 0 {
		t.Errorf("no snapshots: %+v", st)
	}
}

func TestLeadWorstProduct(t *testing.T) {
	apim := leadRow(1, "P1", leadClockOf("atRisk"), leadClockOf("atRisk")) // score 2
	choreo := leadRow(2, "P1", leadClockOf("violated"), nil)               // score 3
	choreo.Repository = "choreo"
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{apim, choreo})
	ov := m.overview(mustFilter(t, m, nil, nil), nil)
	worst := []string{}
	for _, p := range ov.ByProduct {
		if p.Worst {
			worst = append(worst, *p.ProductName)
		}
	}
	if !reflect.DeepEqual(worst, []string{"Choreo"}) {
		t.Errorf("worst = %v, want [Choreo]", worst)
	}
	// Nothing violated or at risk: nobody is worst.
	m = leadModelFor([]domain.ProductDiscussionDashboardRow{leadRow(1, "P1", leadClockOf("onTrack"), nil)})
	for _, p := range m.overview(mustFilter(t, m, nil, nil), nil).ByProduct {
		if p.Worst {
			t.Errorf("%v is worst with a score of 0", *p.ProductName)
		}
	}
	// A tie: the first product in order.
	a := leadRow(1, "P1", leadClockOf("violated"), nil)
	b := leadRow(2, "P1", leadClockOf("violated"), nil)
	b.Repository = "choreo"
	m = leadModelFor([]domain.ProductDiscussionDashboardRow{b, a})
	n := 0
	for _, p := range m.overview(mustFilter(t, m, nil, nil), nil).ByProduct {
		if p.Worst {
			n++
			if *p.ProductName != "API Manager" {
				t.Errorf("tie went to %s, want API Manager", *p.ProductName)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d products are worst, want 1", n)
	}
}

func TestLeadVolumeWeeks(t *testing.T) {
	at := func(d time.Time) time.Time { return d }
	mk := func(n int, opened time.Time, prio string) domain.ProductDiscussionDashboardRow {
		r := leadRow(n, prio, nil, nil)
		r.OpenedOn = at(opened)
		return r
	}
	// dashNow is Wed 18 Nov 2026; this week starts Mon 16 Nov, the first of the 12 on Mon 31 Aug.
	closed := mk(4, time.Date(2026, 11, 10, 9, 0, 0, 0, dashLoc), "P2")
	closed.GitHubState = "CLOSED"
	rows := []domain.ProductDiscussionDashboardRow{
		mk(1, time.Date(2026, 11, 17, 9, 0, 0, 0, dashLoc), "P1"),
		mk(2, time.Date(2026, 11, 15, 23, 30, 0, 0, dashLoc), "P1"), // Sunday: the week of 9 Nov
		mk(3, time.Date(2026, 11, 16, 0, 0, 0, 0, dashLoc), ""),     // Monday 00:00 starts the week
		closed, // a closed one counts too
		mk(5, time.Date(2026, 8, 30, 23, 59, 0, 0, dashLoc), "P1"), // before the 12 weeks
		mk(6, time.Date(2026, 8, 31, 0, 0, 0, 0, dashLoc), "P3"),   // first day of the first week
	}
	m := leadModelFor(rows)
	ov := m.overview(mustFilter(t, m, nil, nil), nil)
	apim := ov.Volume[0]
	if apim.Total != 5 || len(apim.Weeks) != 12 {
		t.Fatalf("volume total %d weeks %d, want 5 and 12", apim.Total, len(apim.Weeks))
	}
	if apim.Weeks[0].WeekStart != "2026-08-31" || apim.Weeks[11].WeekStart != "2026-11-16" || apim.Weeks[10].WeekStart != "2026-11-09" {
		t.Errorf("week starts = %s .. %s", apim.Weeks[0].WeekStart, apim.Weeks[11].WeekStart)
	}
	if apim.Weeks[11].Total != 2 || apim.Weeks[10].Total != 2 || apim.Weeks[0].Total != 1 {
		t.Errorf("weekly totals = %d (this week), %d (last), %d (first)", apim.Weeks[11].Total, apim.Weeks[10].Total, apim.Weeks[0].Total)
	}
	bp := apim.Weeks[11].ByPriority // P0 P1 P2 P3 null
	if len(bp) != 5 || bp[1].N != 1 || bp[4].N != 1 || bp[4].Priority != nil {
		t.Errorf("this week byPriority = %+v", bp)
	}
	if apim.Weeks[10].ByPriority[1].N != 1 || apim.Weeks[10].ByPriority[2].N != 1 {
		t.Errorf("last week byPriority = %+v", apim.Weeks[10].ByPriority)
	}
}

func TestLeadTimeseries(t *testing.T) {
	rows := []domain.ProductDiscussionDashboardRow{
		leadRow(1, "P1", nil, leadClockOf("violated")),
		leadRow(2, "", nil, leadClockOf("violated")),
		leadRow(3, "P2", nil, leadClockOf("onTrack")),
	}
	rows[1].Repository = "choreo"
	m := leadModelFor(rows)
	snap := func(date, id string, prio *string, bucket string) domain.ProductLeadSnapshotRow {
		return domain.ProductLeadSnapshotRow{SnapshotDate: date, WorkItemID: id, Priority: prio, AcknowledgementBucket: "none", ResolutionBucket: bucket}
	}
	snaps := []domain.ProductLeadSnapshotRow{
		snap("2026-11-17", "id-001", sp("P1"), "violated"),
		snap("2026-11-17", "id-002", nil, "violated"),
		snap("2026-11-17", "id-003", sp("P2"), "onTrack"),
		snap("2026-11-12", "id-001", sp("P1"), "atRisk"),
	}
	ts := m.timeseries(mustFilter(t, m, nil, nil), 7, "violated", "priority", LeadClockResolution, snaps)
	if ts.Days != 7 || len(ts.Dates) != 7 || ts.Dates[0] != "2026-11-12" || ts.Dates[6] != "2026-11-18" {
		t.Fatalf("dates = %v", ts.Dates)
	}
	series := map[string]domain.ProductLeadSeries{}
	for _, s := range ts.Series {
		series[s.Key] = s
	}
	if len(ts.Series) != 5 || series["none"].Label != "No priority" || series["P1"].Label != "P1" {
		t.Fatalf("series = %+v", ts.Series)
	}
	if !reflect.DeepEqual(series["P1"].Points, []int{0, 0, 0, 0, 0, 1, 1}) || !reflect.DeepEqual(series["none"].Points, []int{0, 0, 0, 0, 0, 1, 1}) ||
		!reflect.DeepEqual(series["P2"].Points, []int{0, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("points: P1 %v none %v P2 %v", series["P1"].Points, series["none"].Points, series["P2"].Points)
	}
	if ts.Clock == nil || *ts.Clock != LeadClockResolution {
		t.Errorf("clock = %v", ts.Clock)
	}

	ts = m.timeseries(mustFilter(t, m, nil, nil), 7, "atRisk", "none", LeadClockResolution, snaps)
	if len(ts.Series) != 1 || ts.Series[0].Key != "all" || !reflect.DeepEqual(ts.Series[0].Points, []int{1, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("atRisk / none = %+v", ts.Series)
	}
	ts = m.timeseries(mustFilter(t, m, nil, nil), 7, "open", "none", "", snaps)
	if ts.Clock != nil || !reflect.DeepEqual(ts.Series[0].Points, []int{1, 0, 0, 0, 0, 3, 3}) {
		t.Errorf("open = %+v (clock %v)", ts.Series, ts.Clock)
	}
	// The products filter narrows every day.
	ts = m.timeseries(mustFilter(t, m, []string{"Choreo"}, nil), 7, "violated", "none", LeadClockResolution, snaps)
	if !reflect.DeepEqual(ts.Series[0].Points, []int{0, 0, 0, 0, 0, 1, 1}) {
		t.Errorf("Choreo violated = %v", ts.Series[0].Points)
	}
	// No snapshot at all: only today.
	ts = m.timeseries(mustFilter(t, m, nil, nil), 30, "violated", "none", LeadClockResolution, nil)
	if len(ts.Series[0].Points) != 30 || ts.Series[0].Points[29] != 2 || ts.Series[0].Points[28] != 0 {
		t.Errorf("30 days without snapshots = %v", ts.Series[0].Points)
	}
}

// leadItemsFixture has open discussions over every bucket on both clocks, three products, and
// one closed discussion that no list may show.
func leadItemsFixture() []domain.ProductDiscussionDashboardRow {
	var rows []domain.ProductDiscussionDashboardRow
	n := 0
	prios := []string{"P1", "P2", "P3", "P0", "", "P9"}
	repos := []string{"apim", "choreo", "retired", "elsewhere"}
	for _, a := range leadSLABuckets {
		for _, r := range leadSLABuckets {
			n++
			row := leadRow(n, prios[n%len(prios)], leadClockOf(a), leadClockOf(r))
			row.Repository = repos[n%len(repos)]
			row.Title = fmt.Sprintf("Issue %d about %s", n, []string{"auth", "gateway", "portal"}[n%3])
			row.OpenedOn = dashNow.Add(-time.Duration(n) * time.Hour)
			row.LastSyncedOn = tp(dashNow.Add(-time.Duration(100-n) * time.Minute))
			if n%4 == 0 {
				row.GitHubUpdatedOn = tp(dashNow.Add(-time.Duration(n) * 10 * time.Minute))
			}
			if n%5 == 0 {
				row.BoardStatus = sp("WAITING_ON_CS")
				row.BoardWaitsOn = "CS"
			}
			rows = append(rows, row)
		}
	}
	closed := leadRow(99, "P1", leadClockOf("violated"), leadClockOf("violated"))
	closed.GitHubState = "CLOSED"
	return append(rows, closed)
}

func TestLeadItemsTotalMatchesTheOverviewForEveryBucket(t *testing.T) {
	m := leadModelFor(leadItemsFixture())
	for _, filter := range []struct {
		name               string
		products, priority []string
	}{{"no filter", nil, nil}, {"products", []string{"API Manager", "Choreo"}, nil}, {"priorities", nil, []string{"P1", "none"}}, {"both", []string{"Choreo"}, []string{"P2"}}} {
		f := mustFilter(t, m, filter.products, filter.priority)
		ov := m.overview(f, nil)
		items := func(mod func(*leadItemQuery)) domain.ProductLeadItems {
			return m.items(leadItemsQuery(f, mod))
		}
		if got := items(nil).Total; got != ov.Open {
			t.Errorf("%s: items total %d, overview open %d", filter.name, got, ov.Open)
		}
		for _, clock := range []string{LeadClockAcknowledgement, LeadClockResolution} {
			for _, bucket := range leadSLABuckets {
				got := items(func(q *leadItemQuery) { q.Bucket, q.Clock = bucket, clock }).Total
				// The overview's counts over every priority row give the same number.
				want := 0
				for _, p := range ov.ByPriority {
					c := p.Sla.Acknowledgement
					if clock == LeadClockResolution {
						c = p.Sla.Resolution
					}
					want += leadCountOf(c, bucket)
				}
				if filter.priority == nil && got != want {
					t.Errorf("%s: bucket %s on %s: items total %d, overview %d", filter.name, bucket, clock, got, want)
				}
				if bucket == domain.ProductLeadBucketViolated || bucket == domain.ProductLeadBucketAtRisk {
					hero := ov.Hero.Violated
					if bucket == domain.ProductLeadBucketAtRisk {
						hero = ov.Hero.AtRisk
					}
					stat := hero.Acknowledgement
					if clock == LeadClockResolution {
						stat = hero.Resolution
					}
					if stat.N != got {
						t.Errorf("%s: hero %s on %s = %d, items total %d", filter.name, bucket, clock, stat.N, got)
					}
				}
			}
		}
		// Every byProduct and byPriority cell equals the matching items total.
		for _, row := range ov.ByProduct {
			sel := "Unmapped:" + row.Owner + "/" + row.Repository
			if row.ProductName != nil {
				sel = *row.ProductName
			}
			for _, clock := range []string{LeadClockAcknowledgement, LeadClockResolution} {
				counts := row.Sla.Acknowledgement
				if clock == LeadClockResolution {
					counts = row.Sla.Resolution
				}
				rf := mustFilter(t, m, []string{sel}, filter.priority)
				for _, bucket := range leadSLABuckets {
					got := m.items(leadItemsQuery(rf, func(q *leadItemQuery) { q.Bucket, q.Clock = bucket, clock })).Total
					if got != leadCountOf(counts, bucket) {
						t.Errorf("%s: product %s %s %s: items %d, byProduct %d", filter.name, sel, clock, bucket, got, leadCountOf(counts, bucket))
					}
				}
			}
		}
		for _, row := range ov.ByPriority {
			tier := leadPriorityNone
			if row.Priority != nil {
				tier = *row.Priority
			}
			for _, clock := range []string{LeadClockAcknowledgement, LeadClockResolution} {
				counts := row.Sla.Acknowledgement
				if clock == LeadClockResolution {
					counts = row.Sla.Resolution
				}
				pf := mustFilter(t, m, filter.products, []string{tier})
				for _, bucket := range leadSLABuckets {
					got := m.items(leadItemsQuery(pf, func(q *leadItemQuery) { q.Bucket, q.Clock = bucket, clock })).Total
					if got != leadCountOf(counts, bucket) {
						t.Errorf("%s: priority %s %s %s: items %d, byPriority %d", filter.name, tier, clock, bucket, got, leadCountOf(counts, bucket))
					}
				}
			}
		}
		if got := items(func(q *leadItemQuery) { q.Bucket = leadBucketProductSide }).Total; got != ov.Hero.ProductSide.N {
			t.Errorf("%s: productSide items %d, hero %d", filter.name, got, ov.Hero.ProductSide.N)
		}
		attention := items(func(q *leadItemQuery) { q.Bucket = leadBucketAttention })
		for _, it := range attention.Items {
			bad := func(b string) bool { return b == "violated" || b == "atRisk" }
			if !bad(it.Acknowledgement.Bucket) && !bad(it.Resolution.Bucket) {
				t.Errorf("%s: attention item %s has buckets %s / %s", filter.name, it.Number, it.Acknowledgement.Bucket, it.Resolution.Bucket)
			}
		}
	}
}

func TestLeadItemsFilters(t *testing.T) {
	m := leadModelFor(leadItemsFixture())
	f := mustFilter(t, m, nil, nil)
	all := m.items(leadItemsQuery(f, nil))
	if all.Total != 36 || len(all.Items) != 36 {
		t.Fatalf("all = %d / %d, want 36", all.Total, len(all.Items))
	}
	for _, it := range all.Items {
		if it.Number == "PD0000099" {
			t.Fatal("a closed discussion is listed")
		}
	}
	run := func(name string, want func(domain.ProductLeadItem) bool, mod func(*leadItemQuery)) {
		t.Helper()
		got := m.items(leadItemsQuery(f, mod))
		expected := 0
		for _, it := range all.Items {
			if want(it) {
				expected++
			}
		}
		if got.Total != expected || expected == 0 || expected == all.Total {
			t.Errorf("%s: total %d, want %d (of %d; the fixture must split)", name, got.Total, expected, all.Total)
		}
		for _, it := range got.Items {
			if !want(it) {
				t.Errorf("%s: item %s should not match", name, it.Number)
			}
		}
	}
	run("acknowledgementBuckets", func(it domain.ProductLeadItem) bool {
		return it.Acknowledgement.Bucket == "violated" || it.Acknowledgement.Bucket == "paused"
	}, func(q *leadItemQuery) { q.AckBuckets = []string{"violated", "paused"} })
	run("resolutionBuckets", func(it domain.ProductLeadItem) bool { return it.Resolution.Bucket == "none" },
		func(q *leadItemQuery) { q.ResBuckets = []string{"none"} })
	run("statuses", func(it domain.ProductLeadItem) bool { return it.Status == "WAITING_ON_CS" },
		func(q *leadItemQuery) { q.Statuses = []string{"WAITING_ON_CS"} })
	run("untracked", func(it domain.ProductLeadItem) bool { return it.Priority == nil },
		func(q *leadItemQuery) { q.Bucket = leadBucketUntracked })
	run("productSide", func(it domain.ProductLeadItem) bool { return it.WaitsOn != "CS" },
		func(q *leadItemQuery) { q.Bucket = leadBucketProductSide })
	run("q title", func(it domain.ProductLeadItem) bool { return strings.Contains(strings.ToLower(it.Title), "gateway") },
		func(q *leadItemQuery) { q.Q = "GATEWAY" })
	run("products", func(it domain.ProductLeadItem) bool { return it.ProductName != nil && *it.ProductName == "Choreo" },
		func(q *leadItemQuery) { q.Filter = mustFilter(t, m, []string{"choreo"}, nil) })
	run("priorities", func(it domain.ProductLeadItem) bool { return it.Priority != nil && *it.Priority == "P1" },
		func(q *leadItemQuery) { q.Filter = mustFilter(t, m, nil, []string{"P1"}) })
	run("bucket with clock", func(it domain.ProductLeadItem) bool { return it.Resolution.Bucket == "atRisk" },
		func(q *leadItemQuery) { q.Bucket, q.Clock = "atRisk", LeadClockResolution })

	// q as a number: the GitHub issue number or the number of the discussion (PD0000007 is 7);
	// "7" also matches titles that contain it (such as "Issue 17 about ..."), so only the exact number PD0000008 is excluded.
	got := m.items(leadItemsQuery(f, func(q *leadItemQuery) { q.Q = "7" }))
	ids := map[string]bool{}
	for _, it := range got.Items {
		ids[it.Number] = true
	}
	if !ids["PD0000007"] || ids["PD0000008"] {
		t.Errorf("q=7 matched %v", ids)
	}
	got = m.items(leadItemsQuery(f, func(q *leadItemQuery) { q.Q = "pd0000012" }))
	if got.Total != 1 || got.Items[0].Number != "PD0000012" {
		t.Errorf("q=pd0000012 = %+v", got.Items)
	}
	got = m.items(leadItemsQuery(f, func(q *leadItemQuery) { q.Q = "#13" }))
	if got.Total < 1 || got.Items[0].IssueNumber == 0 {
		t.Errorf("q=#13 = %+v", got.Items)
	}
}

func TestLeadItemsSortAndPaging(t *testing.T) {
	m := leadModelFor(leadItemsFixture())
	f := mustFilter(t, m, nil, nil)
	list := func(mod func(*leadItemQuery)) []domain.ProductLeadItem {
		return m.items(leadItemsQuery(f, mod)).Items
	}
	pct := func(it domain.ProductLeadItem) float64 {
		best := 0.0
		for _, c := range []domain.ProductLeadItemClock{it.Acknowledgement, it.Resolution} {
			if c.Bucket != domain.ProductLeadBucketFinished && c.Bucket != domain.ProductLeadBucketNone && c.Sla.Percentage > best {
				best = c.Sla.Percentage
			}
		}
		return best
	}
	for _, order := range []string{"desc", "asc"} {
		sign := 1.0
		if order == "asc" {
			sign = -1
		}
		for name, key := range map[string]func(domain.ProductLeadItem) float64{
			leadSortSLAPercentage: pct,
			leadSortAckPercentage: func(it domain.ProductLeadItem) float64 { return it.Acknowledgement.Sla.Percentage },
			leadSortResPercentage: func(it domain.ProductLeadItem) float64 { return it.Resolution.Sla.Percentage },
			leadSortCreated:       func(it domain.ProductLeadItem) float64 { return float64(it.OpenedOn.Unix()) },
			leadSortUpdated: func(it domain.ProductLeadItem) float64 {
				if it.UpdatedOn == nil {
					return 0
				}
				return float64(it.UpdatedOn.Unix())
			},
		} {
			got := list(func(q *leadItemQuery) { q.Sort, q.Order = name, order })
			for i := 1; i < len(got); i++ {
				if sign*(key(got[i-1])-key(got[i])) < 0 {
					t.Fatalf("sort %s %s: item %d (%s) before %d (%s) is out of order", name, order, i-1, got[i-1].Number, i, got[i].Number)
				}
			}
		}
	}
	// The updated time is github_updated_on, else last_synced_on.
	byNumber := map[string]domain.ProductLeadItem{}
	for _, it := range list(nil) {
		byNumber[it.Number] = it
	}
	if u := byNumber["PD0000004"].UpdatedOn; u == nil || !u.Equal(dashNow.Add(-40*time.Minute)) {
		t.Errorf("updatedOn of PD0000004 = %v, want github_updated_on", u)
	}
	if u := byNumber["PD0000003"].UpdatedOn; u == nil || !u.Equal(dashNow.Add(-97*time.Minute)) {
		t.Errorf("updatedOn of PD0000003 = %v, want last_synced_on", u)
	}

	// The default sort is the SLA percentage, descending: the first item is the most consumed.
	def := list(nil)
	if pct(def[0]) < pct(def[len(def)-1]) {
		t.Errorf("default order starts with %.1f%% and ends with %.1f%%", pct(def[0]), pct(def[len(def)-1]))
	}

	// Paging: pages tile the whole ordered list; total is the full count.
	full := list(func(q *leadItemQuery) { q.Sort, q.Order = leadSortCreated, "asc" })
	var paged []string
	for off := 0; off < 40; off += 10 {
		res := m.items(leadItemsQuery(f, func(q *leadItemQuery) { q.Sort, q.Order, q.Limit, q.Offset = leadSortCreated, "asc", 10, off }))
		if res.Total != 36 || res.Limit != 10 || res.Offset != off {
			t.Errorf("page at %d: %+v", off, res)
		}
		for _, it := range res.Items {
			paged = append(paged, it.Number)
		}
	}
	var want []string
	for _, it := range full {
		want = append(want, it.Number)
	}
	if !reflect.DeepEqual(paged, want) {
		t.Errorf("pages do not tile the list: %v vs %v", paged, want)
	}
	if res := m.items(leadItemsQuery(f, func(q *leadItemQuery) { q.Offset = 500 })); res.Total != 36 || res.Items == nil || len(res.Items) != 0 {
		t.Errorf("offset past the end = %+v, want total 36 and an empty (non-nil) list", res)
	}
}

func TestLeadSLAPercentageCountsUnfinishedClocksOnly(t *testing.T) {
	ackFinished := dashClock("ACHIEVED", dashNow.Add(-20*time.Hour), tp(dashNow.Add(-1*time.Hour)), 8, true) // breached, stopped
	resRunning := dashClock("IN_PROGRESS", dashNow.Add(-6*time.Hour), nil, 24, false)                        // 25%
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{
		leadRow(1, "P1", ackFinished, resRunning),
		leadRow(2, "P1", nil, nil),
		leadRow(3, "P1", leadClockOf("violated"), resRunning),
	})
	if got := m.issues[0].percentage; got != 25 {
		t.Errorf("percentage with one finished clock = %v, want 25 (the running one)", got)
	}
	if got := m.issues[1].percentage; got != 0 {
		t.Errorf("percentage with no clock = %v, want 0", got)
	}
	if got := m.issues[2].percentage; got != 125 {
		t.Errorf("percentage = %v, want 125 (the larger of the two)", got)
	}
}

func TestLeadItemsCarryNoCaseAccountOrOpener(t *testing.T) {
	r := leadRow(1, "P1", leadClockOf("onTrack"), nil)
	r.OpenedByEmail = sp("someone@example.test")
	r.Cases = []domain.ProductDiscussionDashboardCase{{ID: "c1", Number: "CS0001", Subject: "secret subject", Open: true}}
	r.Case = &r.Cases[0]
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{r})
	b, err := json.Marshal(m.items(leadItemsQuery(mustFilter(t, m, nil, nil), nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"someone@example.test", "CS0001", "secret subject", "openedBy", "case"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("items JSON contains %q: %s", leak, b)
		}
	}
}

func TestLeadSnapshotRowsAreTheOpenDiscussions(t *testing.T) {
	woc := leadRow(2, "P1", leadClockOf("paused"), leadClockOf("paused"))
	woc.BoardStatus = sp("WAITING_ON_CS")
	woc.BoardWaitsOn = "CS"
	closed := leadRow(3, "P1", nil, nil)
	closed.GitHubState = "CLOSED"
	m := newLeadModel([]domain.ProductDiscussionDashboardRow{leadRow(1, "P9", leadClockOf("violated"), nil), woc, closed}, nil, nil, nil, dashNow, dashLoc)
	rows := m.snapshotRows()
	if len(rows) != 2 {
		t.Fatalf("snapshot rows = %d, want 2 (the open ones)", len(rows))
	}
	if r := rows[0]; r.WorkItemID != "id-001" || r.Priority == nil || *r.Priority != "P9" || r.AcknowledgementBucket != "violated" || r.ResolutionBucket != "none" || !r.OnProductSide || r.WaitsOn != "PRODUCT_TEAM" {
		t.Errorf("row 0 = %+v (the stored priority is kept even without a policy)", r)
	}
	if r := rows[1]; r.OnProductSide || r.WaitsOn != "CS" || r.Status == nil || *r.Status != "WAITING_ON_CS" {
		t.Errorf("row 1 = %+v", r)
	}
}

func TestLeadProductListHasActiveProductsAndThoseWithDiscussions(t *testing.T) {
	r := leadRow(1, "P1", nil, nil)
	r.Repository = "retired"
	for _, c := range []struct {
		rows []domain.ProductDiscussionDashboardRow
		want []string
	}{
		{nil, []string{"API Manager", "Choreo"}},
		{[]domain.ProductDiscussionDashboardRow{r}, []string{"API Manager", "Choreo", "Retired"}},
	} {
		m := leadModelFor(c.rows)
		got := []string{}
		for _, o := range m.options().Products {
			got = append(got, *o.ProductName)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("products = %v, want %v", got, c.want)
		}
	}
}

// A paused clock that is already over its budget is violated: the bucket follows the state
// BREACHED, and only a finished clock escapes it (pins the current behaviour).
func TestLeadPausedClockOverBudgetIsViolated(t *testing.T) {
	c := dashClock("PAUSED", dashNow.Add(-12*time.Hour), nil, 8, false)
	c.PausedOn = tp(dashNow.Add(-1 * time.Hour)) // 11h consumed of 8h when it paused
	m := leadModelFor([]domain.ProductDiscussionDashboardRow{leadRow(1, "P1", nil, c)})
	got := m.issues[0].res
	if got.sla.State != domain.ProductDiscussionSLABreached || got.bucket != domain.ProductLeadBucketViolated {
		t.Errorf("paused over budget = state %s bucket %s, want BREACHED and violated", got.sla.State, got.bucket)
	}
	ov := m.overview(mustFilter(t, m, nil, nil), nil)
	if ov.Hero.Violated.Resolution.N != 1 || ov.ByPriority[1].Sla.Resolution.Paused != 0 {
		t.Errorf("hero %+v, byPriority P1 %+v", ov.Hero.Violated.Resolution, ov.ByPriority[1].Sla.Resolution)
	}
}

// A stored priority that is no tier (any more) is read through the snapshot rows as null: its
// series is "none" and the unfiltered hero spark counts it.
func TestLeadSnapshotWithANonTierPriorityCountsAsNull(t *testing.T) {
	m := leadModelFor(nil)
	snaps := []domain.ProductLeadSnapshotRow{
		{SnapshotDate: "2026-11-17", WorkItemID: "gone-1", Priority: sp("P9"), AcknowledgementBucket: "none", ResolutionBucket: "violated"},
		{SnapshotDate: "2026-11-17", WorkItemID: "gone-2", Priority: sp("P1"), AcknowledgementBucket: "none", ResolutionBucket: "violated"},
		{SnapshotDate: "2026-11-17", WorkItemID: "gone-3", AcknowledgementBucket: "none", ResolutionBucket: "violated"},
	}
	ts := m.timeseries(mustFilter(t, m, nil, nil), 7, "violated", "priority", LeadClockResolution, snaps)
	points := map[string][]int{}
	for _, s := range ts.Series {
		points[s.Key] = s.Points
	}
	if points["none"][5] != 2 || points["P1"][5] != 1 {
		t.Errorf("series on 17 Nov: none %v P1 %v, want 2 and 1", points["none"], points["P1"])
	}
	ov := m.overview(mustFilter(t, m, nil, nil), snaps)
	if got := ov.Hero.Violated.Resolution.Spark[14]; got != 3 {
		t.Errorf("hero spark[14] = %d, want 3", got)
	}
	ov = m.overview(mustFilter(t, m, nil, []string{"none"}), snaps)
	if got := ov.Hero.Violated.Resolution.Spark[14]; got != 2 {
		t.Errorf("hero spark[14] under priorities=none = %d, want 2", got)
	}
}

func TestLeadStatusOptions(t *testing.T) {
	statuses := []domain.ProductLeadStatus{
		{RawStatus: "In Progress", NormalizedStatus: "IN_PROGRESS", WaitsOn: "PRODUCT_TEAM"},
		{RawStatus: "Doing", NormalizedStatus: "IN_PROGRESS", WaitsOn: "PRODUCT_TEAM"}, // two columns, one status
		{RawStatus: "WOW", NormalizedStatus: "WAITING_ON_PRODUCT_TEAM", WaitsOn: "PRODUCT_TEAM"},
		{RawStatus: "WOC", NormalizedStatus: "WAITING_ON_CS", WaitsOn: "CS"},
		{RawStatus: "Open", NormalizedStatus: "OPEN", WaitsOn: "PRODUCT_TEAM"},
		{RawStatus: "Resolved", NormalizedStatus: "RESOLVED", WaitsOn: "NOBODY", IsTerminal: true},
		{RawStatus: "Closed", NormalizedStatus: "CLOSED", WaitsOn: "NOBODY", IsTerminal: true},
		{RawStatus: "Done?", NormalizedStatus: "ODDITY", WaitsOn: "NOBODY", IsTerminal: true}, // terminal row: left out
		{RawStatus: "Elsewhere", NormalizedStatus: "OTHER", WaitsOn: "CUSTOMER"},
		{RawStatus: "Customer", NormalizedStatus: "WAITING_ON_CUSTOMER", WaitsOn: "CUSTOMER"},
	}
	extra := leadRow(1, "P1", nil, nil)
	extra.BoardStatus = sp("MYSTERY") // present in the open set, in no map row
	closed := leadRow(2, "P1", nil, nil)
	closed.BoardStatus = sp("RETIRED_STATE")
	closed.GitHubState = "CLOSED" // not open: its state is not offered
	m := newLeadModel([]domain.ProductDiscussionDashboardRow{extra, closed}, leadMaps, leadPolicies(), statuses, dashNow, dashLoc)
	got := m.options().Statuses
	want := []domain.ProductLeadStatusOption{
		{Status: "OPEN", WaitsOn: "PRODUCT_TEAM"}, {Status: "REOPENED", WaitsOn: "PRODUCT_TEAM"},
		{Status: "IN_PROGRESS", WaitsOn: "PRODUCT_TEAM"}, {Status: "WAITING_ON_CS", WaitsOn: "CS"},
		{Status: "WAITING_ON_CUSTOMER", WaitsOn: "CUSTOMER"}, {Status: "WAITING_ON_PRODUCT_TEAM", WaitsOn: "PRODUCT_TEAM"},
		{Status: "MYSTERY", WaitsOn: "PRODUCT_TEAM"}, {Status: "OTHER", WaitsOn: "CUSTOMER"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("statuses = %+v\nwant      %+v", got, want)
	}
	// With no map at all the code's own states are still there, once each.
	got = leadModelFor(nil).options().Statuses
	names := []string{}
	for _, s := range newLeadModel(nil, nil, nil, nil, dashNow, dashLoc).options().Statuses {
		names = append(names, s.Status)
	}
	if !reflect.DeepEqual(names, []string{"OPEN", "REOPENED", "OTHER"}) {
		t.Errorf("statuses with no map = %v", names)
	}
	seen := map[string]bool{}
	for _, s := range got {
		if seen[s.Status] || s.Status == "RESOLVED" || s.Status == "CLOSED" {
			t.Errorf("status %s duplicated or terminal", s.Status)
		}
		seen[s.Status] = true
	}
}
