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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/slacondition"
)

// The one place that defines the product-lead dashboard's figures (product-lead dashboard
// contract section 1). The three reads and the snapshot all go through leadModel: it reads
// no database and no clock (now is passed in), so every definition is unit-tested. The
// product, opened-on, effective state, open and waits-on definitions are the phase 4 ones
// (evaluateDashboardIssue). No priority is named here: the tiers are the priority=X terms
// of the active product discussion sla_policy rows.

const (
	// Clock names of the query parameters.
	LeadClockAcknowledgement = "acknowledgement"
	LeadClockResolution      = "resolution"

	// Item buckets that need no clock, next to the six SLA buckets.
	leadBucketProductSide = "productSide"
	leadBucketAttention   = "attention"
	leadBucketUntracked   = "untracked"

	// leadPriorityNone is the priorities filter value (and the timeseries series key) of the
	// untracked priority.
	leadPriorityNone = "none"
	// leadUnmappedPrefix starts a products filter value naming an unmapped repository.
	leadUnmappedPrefix = "Unmapped:"

	// sla_policy.target values of the two clocks.
	leadTargetResponse   = "RESPONSE"
	leadTargetResolution = "RESOLUTION"

	leadSparkDays   = 16
	leadVolumeWeeks = 12

	// Item sorts.
	leadSortSLAPercentage = "slaPercentage"
	leadSortAckPercentage = "acknowledgementPercentage"
	leadSortResPercentage = "resolutionPercentage"
	leadSortCreated       = "created"
	leadSortUpdated       = "updated"
)

var leadSLABuckets = []string{
	domain.ProductLeadBucketViolated, domain.ProductLeadBucketAtRisk, domain.ProductLeadBucketOnTrack,
	domain.ProductLeadBucketPaused, domain.ProductLeadBucketFinished, domain.ProductLeadBucketNone,
}

// leadTier is a priority tier with the budget of each of its clocks (nil: it has none).
type leadTier struct {
	Key      string
	Ack, Res *domain.ProductLeadClockBudget
}

// leadPriorityTerms are the values X of the priority=X equality terms of a start condition,
// read with the SLA condition parser.
func leadPriorityTerms(startCondition string) []string {
	var out []string
	for _, group := range slacondition.Parse(startCondition) {
		for _, or := range group {
			for _, c := range or {
				if c.Field == "priority" && c.Op == slacondition.OpEqual {
					if v := strings.TrimSpace(c.Value); v != "" {
						out = append(out, v)
					}
				}
			}
		}
	}
	return out
}

// leadChunk is the leading run of digits, or of non-digits, of s.
func leadChunk(s string) (chunk string, digits bool) {
	digits = s[0] >= '0' && s[0] <= '9'
	i := 1
	for i < len(s) && (s[i] >= '0' && s[i] <= '9') == digits {
		i++
	}
	return s[:i], digits
}

// naturalLess orders P2 before P10: digit runs compare as numbers, the rest as text.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		ac, ad := leadChunk(a)
		bc, bd := leadChunk(b)
		if ad && bd {
			ta, tb := strings.TrimLeft(ac, "0"), strings.TrimLeft(bc, "0")
			if len(ta) != len(tb) {
				return len(ta) < len(tb)
			}
			if ta != tb {
				return ta < tb
			}
		} else if ac != bc {
			return ac < bc
		}
		a, b = a[len(ac):], b[len(bc):]
	}
	return len(a) < len(b)
}

// leadTiersFromPolicies builds the tier list, in natural order, from the active policies:
// a tier exists once a policy has a priority=X term; its acknowledgement budget is the
// RESPONSE policy's, its resolution budget the RESOLUTION policy's (the first by name when
// two policies claim the same tier and clock).
func leadTiersFromPolicies(policies []domain.ProductLeadPolicy) []leadTier {
	byKey := map[string]*leadTier{}
	for _, p := range policies {
		budget := &domain.ProductLeadClockBudget{BudgetSeconds: int64(p.DurationSeconds), Schedule: p.Schedule}
		for _, key := range leadPriorityTerms(p.StartCondition) {
			t := byKey[key]
			if t == nil {
				t = &leadTier{Key: key}
				byKey[key] = t
			}
			switch p.Target {
			case leadTargetResponse:
				if t.Ack == nil {
					t.Ack = budget
				}
			case leadTargetResolution:
				if t.Res == nil {
					t.Res = budget
				}
			}
		}
	}
	out := make([]leadTier, 0, len(byKey))
	for _, t := range byKey {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool {
		if naturalLess(out[i].Key, out[j].Key) {
			return true
		}
		if naturalLess(out[j].Key, out[i].Key) {
			return false
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// leadClockFinished is true when the clock stopped (ACHIEVED or COMPLETED).
func leadClockFinished(c *domain.ProductDiscussionClock) bool {
	return c != nil && (c.Stage == "ACHIEVED" || c.Stage == "COMPLETED")
}

// leadBucket is the SLA bucket of one clock (contract section 1): no clock is none, a
// finished clock is finished (met, or breached with an end), a breached unfinished one is
// violated, then at risk, paused and on track.
func leadBucket(c *domain.ProductDiscussionClock, sla domain.ProductDiscussionSLA) string {
	switch {
	case sla.State == domain.ProductDiscussionSLANone:
		return domain.ProductLeadBucketNone
	case leadClockFinished(c), sla.State == domain.ProductDiscussionSLAMet:
		return domain.ProductLeadBucketFinished
	case sla.State == domain.ProductDiscussionSLABreached:
		return domain.ProductLeadBucketViolated
	case sla.State == domain.ProductDiscussionSLAAtRisk:
		return domain.ProductLeadBucketAtRisk
	case sla.State == domain.ProductDiscussionSLAPaused:
		return domain.ProductLeadBucketPaused
	default:
		return domain.ProductLeadBucketOnTrack
	}
}

// leadClock is the standing of one clock of a discussion.
type leadClock struct {
	sla      domain.ProductDiscussionSLA
	bucket   string
	finished bool
}

func newLeadClock(c *domain.ProductDiscussionClock, priority *string, now time.Time) leadClock {
	sla := computeProductDiscussionSLA(c, priority, now)
	return leadClock{sla: sla, bucket: leadBucket(c, sla), finished: leadClockFinished(c)}
}

// leadIssue is one discussion with every derived value computed once.
type leadIssue struct {
	dash dashIssue
	// priority is the stored priority when it is a tier, else nil (untracked).
	priority    *string
	status      string
	ack, res    leadClock
	productSide bool
	attention   bool
	// percentage is the larger percentage of the two clocks, counting unfinished clocks
	// only; 0 when neither runs.
	percentage float64
	updatedOn  *time.Time
}

func (i leadIssue) clock(name string) leadClock {
	if name == LeadClockAcknowledgement {
		return i.ack
	}
	return i.res
}

func evaluateLeadIssue(r domain.ProductDiscussionDashboardRow, mappings []domain.ProductDiscussionDashboardMapping, tiers map[string]bool, now time.Time) leadIssue {
	d := evaluateDashboardIssue(r, mappings, now)
	i := leadIssue{dash: d, status: d.state}
	if r.Priority != nil && tiers[strings.TrimSpace(*r.Priority)] {
		p := strings.TrimSpace(*r.Priority)
		i.priority = &p
	}
	i.ack = newLeadClock(r.ResponseClock, r.Priority, now)
	i.res = newLeadClock(r.Clock, r.Priority, now)
	i.productSide = d.open && d.waitsOn != pdWaitsCS
	for _, c := range []leadClock{i.ack, i.res} {
		if c.bucket == domain.ProductLeadBucketViolated || c.bucket == domain.ProductLeadBucketAtRisk {
			i.attention = true
		}
		if !c.finished && c.sla.State != domain.ProductDiscussionSLANone && c.sla.Percentage > i.percentage {
			i.percentage = c.sla.Percentage
		}
	}
	i.updatedOn = r.GitHubUpdatedOn
	if i.updatedOn == nil {
		i.updatedOn = r.LastSyncedOn
	}
	return i
}

// leadGroup is one product (or one unmapped repository) of the dashboard.
type leadGroup struct {
	key   dashProductKey
	name  *string
	owner string
	repo  string
}

// leadModel is every discussion evaluated at now, with the tiers and the product list.
type leadModel struct {
	now      time.Time
	loc      *time.Location
	issues   []leadIssue
	byID     map[string]int
	tiers    []leadTier
	tierSet  map[string]bool
	groups   []leadGroup
	statuses []domain.ProductLeadStatus
	// statusOptions are the effective states an open discussion can carry.
	statusOptions []domain.ProductLeadStatusOption
}

func newLeadModel(rows []domain.ProductDiscussionDashboardRow, mappings []domain.ProductDiscussionDashboardMapping,
	policies []domain.ProductLeadPolicy, statuses []domain.ProductLeadStatus, now time.Time, loc *time.Location) *leadModel {
	if loc == nil {
		loc = time.UTC
	}
	m := &leadModel{now: now, loc: loc, byID: map[string]int{}, tierSet: map[string]bool{}, statuses: statuses}
	m.tiers = leadTiersFromPolicies(policies)
	for _, t := range m.tiers {
		m.tierSet[t.Key] = true
	}
	m.issues = make([]leadIssue, 0, len(rows))
	for _, r := range rows {
		i := evaluateLeadIssue(r, mappings, m.tierSet, now)
		m.byID[r.ID] = len(m.issues)
		m.issues = append(m.issues, i)
	}
	m.groups = leadGroups(m.issues, mappings)
	m.statusOptions = leadStatusOptions(statuses, m.issues)
	return m
}

// leadGroups lists every mapped product that is active or has a discussion, and every
// unmapped repository that has one. A product's owner and repository are those of its
// active mapping row (then the smallest owner and repository).
func leadGroups(issues []leadIssue, mappings []domain.ProductDiscussionDashboardMapping) []leadGroup {
	byKey := map[dashProductKey]*leadGroup{}
	best := map[string]*domain.ProductDiscussionDashboardMapping{}
	for i := range mappings {
		mp := &mappings[i]
		k := strings.ToLower(mp.ProductName)
		b := best[k]
		switch {
		case b == nil, mp.IsActive && !b.IsActive:
			best[k] = mp
		case mp.IsActive == b.IsActive && (normRepoPart(mp.Owner)+"/"+normRepoPart(mp.Repository) < normRepoPart(b.Owner)+"/"+normRepoPart(b.Repository)):
			best[k] = mp
		}
	}
	add := func(mp *domain.ProductDiscussionDashboardMapping) {
		k := dashProductKey{mapped: true, name: strings.ToLower(mp.ProductName)}
		if byKey[k] == nil {
			name := mp.ProductName
			byKey[k] = &leadGroup{key: k, name: &name, owner: mp.Owner, repo: mp.Repository}
		}
	}
	for _, mp := range best {
		if mp.IsActive {
			add(mp)
		}
	}
	for _, i := range issues {
		k := i.dash.key()
		if byKey[k] != nil {
			continue
		}
		if i.dash.productName != nil {
			add(best[k.name])
		} else {
			byKey[k] = &leadGroup{key: k, owner: i.dash.row.Owner, repo: i.dash.row.Repository}
		}
	}
	out := make([]leadGroup, 0, len(byKey))
	for _, g := range byKey {
		out = append(out, *g)
	}
	sort.Slice(out, func(a, b int) bool {
		return lessNameNullsLast(out[a].name, out[a].owner, out[a].repo, out[b].name, out[b].owner, out[b].repo)
	})
	return out
}

// leadFilter is the validated products and priorities filter of a request.
type leadFilter struct {
	productNames map[string]bool // lower-cased product names
	unmapped     map[string]bool // normalised owner/repository
	priorities   map[string]bool // tier keys, or leadPriorityNone
	// productValues and priorityValues are the filter as given.
	productValues  []string
	priorityValues []string
}

func (f leadFilter) hasProducts() bool { return len(f.productValues) > 0 }

func (f leadFilter) matchProduct(d dashIssue) bool {
	if !f.hasProducts() {
		return true
	}
	if d.productName != nil {
		return f.productNames[strings.ToLower(*d.productName)]
	}
	return f.unmapped[d.key().name]
}

func leadPriorityKey(p *string) string {
	if p == nil {
		return leadPriorityNone
	}
	return *p
}

func (f leadFilter) matchPriority(p *string) bool {
	return len(f.priorityValues) == 0 || f.priorities[leadPriorityKey(p)]
}

// newFilter validates a products and a priorities filter against the products and tiers
// the model knows.
func (m *leadModel) newFilter(products, priorities []string) (leadFilter, error) {
	f := leadFilter{productNames: map[string]bool{}, unmapped: map[string]bool{}, priorities: map[string]bool{},
		productValues: []string{}, priorityValues: []string{}}
	for _, raw := range products {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		f.productValues = append(f.productValues, v)
		if len(v) >= len(leadUnmappedPrefix) && strings.EqualFold(v[:len(leadUnmappedPrefix)], leadUnmappedPrefix) {
			parts := strings.SplitN(v[len(leadUnmappedPrefix):], "/", 2)
			key := ""
			if len(parts) == 2 {
				key = normRepoPart(parts[0]) + "/" + normRepoPart(parts[1])
			}
			found := false
			for _, g := range m.groups {
				if g.name == nil && g.key.name == key {
					found = true
				}
			}
			if !found {
				return f, &apierror.ValidationError{Msg: "products: " + strconv.Quote(v) + " is not an unmapped repository (Unmapped:<owner>/<repository>)"}
			}
			f.unmapped[key] = true
			continue
		}
		found := false
		for _, g := range m.groups {
			if g.name != nil && strings.EqualFold(*g.name, v) {
				found = true
			}
		}
		if !found {
			return f, &apierror.ValidationError{Msg: "products: unknown product " + strconv.Quote(v)}
		}
		f.productNames[strings.ToLower(v)] = true
	}
	for _, raw := range priorities {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		f.priorityValues = append(f.priorityValues, v)
		switch {
		case strings.EqualFold(v, leadPriorityNone):
			f.priorities[leadPriorityNone] = true
		case m.tierSet[v]:
			f.priorities[v] = true
		default:
			return f, &apierror.ValidationError{Msg: "priorities: " + strconv.Quote(v) + " is neither a priority tier nor \"none\""}
		}
	}
	return f, nil
}

// open lists the open discussions that pass the given parts of the filter.
func (m *leadModel) open(products, priorities leadFilterPart, f leadFilter) []leadIssue {
	var out []leadIssue
	for _, i := range m.issues {
		if !i.dash.open {
			continue
		}
		if products == leadApply && !f.matchProduct(i.dash) {
			continue
		}
		if priorities == leadApply && !f.matchPriority(i.priority) {
			continue
		}
		out = append(out, i)
	}
	return out
}

type leadFilterPart bool

const (
	leadApply leadFilterPart = true
	leadSkip  leadFilterPart = false
)

func addLeadBucket(c *domain.ProductLeadSlaCounts, bucket string) {
	switch bucket {
	case domain.ProductLeadBucketViolated:
		c.Violated++
	case domain.ProductLeadBucketAtRisk:
		c.AtRisk++
	case domain.ProductLeadBucketOnTrack:
		c.OnTrack++
	case domain.ProductLeadBucketPaused:
		c.Paused++
	case domain.ProductLeadBucketFinished:
		c.Finished++
	default:
		c.None++
	}
}

func (m *leadModel) options() domain.ProductLeadOptions {
	o := domain.ProductLeadOptions{
		Products:   make([]domain.ProductLeadProductOption, 0, len(m.groups)),
		Priorities: make([]domain.ProductLeadPriorityOption, 0, len(m.tiers)),
		Statuses:   make([]domain.ProductLeadStatusOption, 0, len(m.statusOptions)),
	}
	for _, g := range m.groups {
		o.Products = append(o.Products, domain.ProductLeadProductOption{ProductName: g.name, Owner: g.owner, Repository: g.repo})
	}
	for _, t := range m.tiers {
		o.Priorities = append(o.Priorities, domain.ProductLeadPriorityOption{Priority: t.Key, Acknowledgement: t.Ack, Resolution: t.Res})
	}
	o.Statuses = append(o.Statuses, m.statusOptions...)
	return o
}

// leadOtherStatus is the normalised status of a board column the map does not know.
const leadOtherStatus = "OTHER"

// leadStatusOptions lists every effective state an open discussion can carry, each once:
// OPEN and REOPENED, the non-terminal normalised statuses of the board status map (RESOLVED,
// CLOSED and terminal rows left out) by name, any state present in the open set that is not
// listed yet, and OTHER last. WaitsOn is what the code gives a discussion in that state: CS
// for WAITING_ON_CS, else the map's value (the first row by raw column name), else the
// product team.
func leadStatusOptions(statuses []domain.ProductLeadStatus, issues []leadIssue) []domain.ProductLeadStatusOption {
	mapWaits := map[string]string{}
	var mapped []string
	for _, st := range statuses {
		if st.IsTerminal || st.NormalizedStatus == pdStateResolved || st.NormalizedStatus == pdStateClosed {
			continue
		}
		if _, ok := mapWaits[st.NormalizedStatus]; !ok {
			mapWaits[st.NormalizedStatus] = st.WaitsOn
			mapped = append(mapped, st.NormalizedStatus)
		}
	}
	waitsFor := func(status string) string {
		if status == pdStateWOC {
			return pdWaitsCS
		}
		return productDiscussionWaitsOn(status, mapWaits[status])
	}
	seen := map[string]bool{}
	var order []string
	add := func(status string) {
		if status != "" && !seen[status] && status != leadOtherStatus {
			seen[status] = true
			order = append(order, status)
		}
	}
	add(pdStateOpen)
	add(pdStateReopened)
	sort.Strings(mapped)
	for _, st := range mapped {
		add(st)
	}
	var extra []string
	for _, i := range issues {
		if i.dash.open && !seen[i.status] && i.status != leadOtherStatus {
			seen[i.status] = true
			extra = append(extra, i.status)
		}
	}
	sort.Strings(extra)
	order = append(order, extra...)
	order = append(order, leadOtherStatus)
	out := make([]domain.ProductLeadStatusOption, len(order))
	for k, st := range order {
		out[k] = domain.ProductLeadStatusOption{Status: st, WaitsOn: waitsFor(st)}
	}
	return out
}

// leadDayStart is midnight of t's calendar day in loc.
func leadDayStart(t time.Time, loc *time.Location) time.Time {
	d := t.In(loc)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

const leadDateLayout = "2006-01-02"

// leadDates are the n calendar days ending today (inclusive), oldest first, YYYY-MM-DD.
func leadDates(now time.Time, loc *time.Location, n int) []string {
	today := leadDayStart(now, loc)
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = today.AddDate(0, 0, i-(n-1)).Format(leadDateLayout)
	}
	return out
}

// snapshotPriority is the priority of a snapshot row as the dashboard reads it now: the
// stored one when it is a tier, else nil.
func (m *leadModel) snapshotPriority(s domain.ProductLeadSnapshotRow) *string {
	if s.Priority != nil && m.tierSet[strings.TrimSpace(*s.Priority)] {
		p := strings.TrimSpace(*s.Priority)
		return &p
	}
	return nil
}

// snapshotsByDate groups the snapshot rows by day, keeping those whose discussion passes
// the filter. A row whose discussion is no longer loaded has no product: it is dropped
// when a products filter is set and kept otherwise. skipPriorities leaves the priorities
// filter out (the timeseries has none).
func (m *leadModel) snapshotsByDate(f leadFilter, snaps []domain.ProductLeadSnapshotRow, skipPriorities bool) map[string][]domain.ProductLeadSnapshotRow {
	out := map[string][]domain.ProductLeadSnapshotRow{}
	for _, s := range snaps {
		if idx, ok := m.byID[s.WorkItemID]; ok {
			if !f.matchProduct(m.issues[idx].dash) {
				continue
			}
		} else if f.hasProducts() {
			continue
		}
		if !skipPriorities && !f.matchPriority(m.snapshotPriority(s)) {
			continue
		}
		out[s.SnapshotDate] = append(out[s.SnapshotDate], s)
	}
	return out
}

// stat is a headline: today live, the 15 days before from the snapshots (a day without a
// snapshot is 0), delta = today minus yesterday.
func (m *leadModel) stat(live []leadIssue, byDate map[string][]domain.ProductLeadSnapshotRow,
	liveMatch func(leadIssue) bool, snapMatch func(domain.ProductLeadSnapshotRow) bool) domain.ProductLeadStat {
	dates := leadDates(m.now, m.loc, leadSparkDays)
	spark := make([]int, leadSparkDays)
	for d := 0; d < leadSparkDays-1; d++ {
		for _, s := range byDate[dates[d]] {
			if snapMatch(s) {
				spark[d]++
			}
		}
	}
	for _, i := range live {
		if liveMatch(i) {
			spark[leadSparkDays-1]++
		}
	}
	return domain.ProductLeadStat{N: spark[leadSparkDays-1], Delta: spark[leadSparkDays-1] - spark[leadSparkDays-2], Spark: spark}
}

func leadSnapshotBucket(s domain.ProductLeadSnapshotRow, clock string) string {
	if clock == LeadClockAcknowledgement {
		return s.AcknowledgementBucket
	}
	return s.ResolutionBucket
}

func leadWorstScore(r domain.ProductLeadProductRow) int {
	return 3*(r.Sla.Acknowledgement.Violated+r.Sla.Resolution.Violated) + r.Sla.Acknowledgement.AtRisk + r.Sla.Resolution.AtRisk
}

// overview is GET /product-work-items/lead-dashboard: products filters everything except
// byProduct, volume and options; priorities everything except byPriority and options.
func (m *leadModel) overview(f leadFilter, snaps []domain.ProductLeadSnapshotRow) domain.ProductLeadDashboard {
	out := domain.ProductLeadDashboard{
		GeneratedOn: m.now.In(m.loc),
		Filters:     domain.ProductLeadFilters{Products: f.productValues, Priorities: f.priorityValues},
		Options:     m.options(),
	}
	live := m.open(leadApply, leadApply, f)
	out.Open = len(live)
	byDate := m.snapshotsByDate(f, snaps, false)
	bucketIs := func(clock, bucket string) (func(leadIssue) bool, func(domain.ProductLeadSnapshotRow) bool) {
		return func(i leadIssue) bool { return i.clock(clock).bucket == bucket },
			func(s domain.ProductLeadSnapshotRow) bool { return leadSnapshotBucket(s, clock) == bucket }
	}
	for _, c := range []struct {
		clock string
		dst   func(*domain.ProductLeadHero) *domain.ProductLeadStat
		which string
	}{
		{LeadClockAcknowledgement, func(h *domain.ProductLeadHero) *domain.ProductLeadStat { return &h.Violated.Acknowledgement }, domain.ProductLeadBucketViolated},
		{LeadClockResolution, func(h *domain.ProductLeadHero) *domain.ProductLeadStat { return &h.Violated.Resolution }, domain.ProductLeadBucketViolated},
		{LeadClockAcknowledgement, func(h *domain.ProductLeadHero) *domain.ProductLeadStat { return &h.AtRisk.Acknowledgement }, domain.ProductLeadBucketAtRisk},
		{LeadClockResolution, func(h *domain.ProductLeadHero) *domain.ProductLeadStat { return &h.AtRisk.Resolution }, domain.ProductLeadBucketAtRisk},
	} {
		lm, sm := bucketIs(c.clock, c.which)
		*c.dst(&out.Hero) = m.stat(live, byDate, lm, sm)
	}
	out.Hero.ProductSide = m.stat(live, byDate,
		func(i leadIssue) bool { return i.productSide },
		func(s domain.ProductLeadSnapshotRow) bool { return s.OnProductSide })

	// byProduct: every product, the priorities filter only.
	rows := map[dashProductKey]*domain.ProductLeadProductRow{}
	out.ByProduct = make([]domain.ProductLeadProductRow, len(m.groups))
	for gi, g := range m.groups {
		out.ByProduct[gi] = domain.ProductLeadProductRow{ProductName: g.name, Owner: g.owner, Repository: g.repo}
		rows[g.key] = &out.ByProduct[gi]
	}
	for _, i := range m.open(leadSkip, leadApply, f) {
		r := rows[i.dash.key()]
		r.Open++
		addLeadBucket(&r.Sla.Acknowledgement, i.ack.bucket)
		addLeadBucket(&r.Sla.Resolution, i.res.bucket)
	}
	worst, worstScore := -1, 0
	for gi := range out.ByProduct {
		if s := leadWorstScore(out.ByProduct[gi]); s > worstScore {
			worst, worstScore = gi, s
		}
	}
	if worst >= 0 {
		out.ByProduct[worst].Worst = true
	}

	// byPriority: every tier in order, then untracked; the products filter only.
	out.ByPriority = make([]domain.ProductLeadPriorityRow, len(m.tiers)+1)
	for ti, t := range m.tiers {
		key := t.Key
		out.ByPriority[ti].Priority = &key
	}
	for _, i := range m.open(leadApply, leadSkip, f) {
		r := &out.ByPriority[m.priorityIndex(i.priority)]
		r.Open++
		addLeadBucket(&r.Sla.Acknowledgement, i.ack.bucket)
		addLeadBucket(&r.Sla.Resolution, i.res.bucket)
	}

	out.Volume = m.volume(f)
	return out
}

// priorityIndex is the position of a priority in "every tier, then untracked".
func (m *leadModel) priorityIndex(p *string) int {
	if p != nil {
		for ti, t := range m.tiers {
			if t.Key == *p {
				return ti
			}
		}
	}
	return len(m.tiers)
}

func (m *leadModel) priorityCounts() []domain.ProductLeadPriorityCount {
	out := make([]domain.ProductLeadPriorityCount, len(m.tiers)+1)
	for ti, t := range m.tiers {
		key := t.Key
		out[ti].Priority = &key
	}
	return out
}

// volume is the discussions opened per week (Monday, Asia/Kolkata) over the last 12 weeks,
// open or not, for every product; the priorities filter applies, the products filter does not.
func (m *leadModel) volume(f leadFilter) []domain.ProductLeadVolume {
	thisWeek := dashboardBucketStart(m.now, DashboardBucketWeek, m.loc)
	starts := make([]time.Time, leadVolumeWeeks)
	out := make([]domain.ProductLeadVolume, len(m.groups))
	index := map[dashProductKey]int{}
	for wi := range starts {
		starts[wi] = thisWeek.AddDate(0, 0, (wi-(leadVolumeWeeks-1))*7)
	}
	for gi, g := range m.groups {
		out[gi] = domain.ProductLeadVolume{ProductName: g.name, Owner: g.owner, Repository: g.repo,
			Weeks: make([]domain.ProductLeadVolumeWeek, leadVolumeWeeks)}
		for wi, s := range starts {
			out[gi].Weeks[wi] = domain.ProductLeadVolumeWeek{WeekStart: s.Format(leadDateLayout), ByPriority: m.priorityCounts()}
		}
		index[g.key] = gi
	}
	end := starts[leadVolumeWeeks-1].AddDate(0, 0, 7)
	for _, i := range m.issues {
		opened := i.dash.row.OpenedOn
		if !f.matchPriority(i.priority) || opened.Before(starts[0]) || !opened.Before(end) {
			continue
		}
		v := &out[index[i.dash.key()]]
		for wi := leadVolumeWeeks - 1; wi >= 0; wi-- {
			if !opened.Before(starts[wi]) {
				w := &v.Weeks[wi]
				w.Total++
				w.ByPriority[m.priorityIndex(i.priority)].N++
				v.Total++
				break
			}
		}
	}
	return out
}

// timeseries is GET /product-work-items/lead-dashboard/timeseries: one point per day over
// the last days days. Past days are the snapshots, today is live. Only the products
// filter applies.
func (m *leadModel) timeseries(f leadFilter, days int, metric, groupBy, clock string, snaps []domain.ProductLeadSnapshotRow) domain.ProductLeadTimeseries {
	out := domain.ProductLeadTimeseries{Days: days, Metric: metric, GroupBy: groupBy, Dates: leadDates(m.now, m.loc, days)}
	if clock != "" {
		c := clock
		out.Clock = &c
	}
	var keys, labels []string
	if groupBy == "priority" {
		for _, t := range m.tiers {
			keys, labels = append(keys, t.Key), append(labels, t.Key)
		}
		keys, labels = append(keys, leadPriorityNone), append(labels, "No priority")
	} else {
		keys, labels = []string{"all"}, []string{"All"}
	}
	slot := map[string]int{}
	out.Series = make([]domain.ProductLeadSeries, len(keys))
	for k := range keys {
		slot[keys[k]] = k
		out.Series[k] = domain.ProductLeadSeries{Key: keys[k], Label: labels[k], Points: make([]int, days)}
	}
	seriesOf := func(p *string) int {
		if groupBy != "priority" {
			return 0
		}
		return slot[leadPriorityKey(p)]
	}
	counts := func(bucket string) bool {
		switch metric {
		case "open":
			return true
		case "violated":
			return bucket == domain.ProductLeadBucketViolated
		default:
			return bucket == domain.ProductLeadBucketAtRisk
		}
	}
	dayIndex := map[string]int{}
	for di, d := range out.Dates {
		dayIndex[d] = di
	}
	for date, rows := range m.snapshotsByDate(f, snaps, true) {
		di, ok := dayIndex[date]
		if !ok || di == days-1 {
			continue
		}
		for _, s := range rows {
			if counts(leadSnapshotBucket(s, clock)) {
				out.Series[seriesOf(m.snapshotPriority(s))].Points[di]++
			}
		}
	}
	for _, i := range m.open(leadApply, leadSkip, f) {
		if counts(i.clock(clock).bucket) {
			out.Series[seriesOf(i.priority)].Points[days-1]++
		}
	}
	return out
}

// leadItemQuery is a validated items request.
type leadItemQuery struct {
	Filter                 leadFilter
	Statuses               []string
	Bucket, Clock          string
	AckBuckets, ResBuckets []string
	Q                      string
	Sort, Order            string
	Limit, Offset          int
}

func leadContains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func leadAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// leadMatchesQuery: q is a substring of the title, the work item number, or a number equal
// to the GitHub issue number or to the number of the work item (PD0000123 is 123).
func leadMatchesQuery(i leadIssue, q string) bool {
	q = strings.TrimSpace(q)
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(i.dash.row.Title), strings.ToLower(q)) || strings.EqualFold(i.dash.row.Number, q) {
		return true
	}
	digits := strings.TrimPrefix(q, "#")
	if !leadAllDigits(digits) {
		return false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return false
	}
	if i.dash.row.IssueNumber == n {
		return true
	}
	if suffix := strings.TrimLeft(i.dash.row.Number, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz-_"); leadAllDigits(suffix) {
		if pn, err := strconv.Atoi(suffix); err == nil && pn == n {
			return true
		}
	}
	return false
}

func (q leadItemQuery) matches(i leadIssue) bool {
	switch q.Bucket {
	case leadBucketProductSide:
		if !i.productSide {
			return false
		}
	case leadBucketAttention:
		if !i.attention {
			return false
		}
	case leadBucketUntracked:
		if i.priority != nil {
			return false
		}
	case "":
	default:
		if i.clock(q.Clock).bucket != q.Bucket {
			return false
		}
	}
	if len(q.Statuses) > 0 && !leadContains(q.Statuses, i.status) {
		return false
	}
	if len(q.AckBuckets) > 0 && !leadContains(q.AckBuckets, i.ack.bucket) {
		return false
	}
	if len(q.ResBuckets) > 0 && !leadContains(q.ResBuckets, i.res.bucket) {
		return false
	}
	return leadMatchesQuery(i, q.Q)
}

func leadItem(i leadIssue) domain.ProductLeadItem {
	d := i.dash
	return domain.ProductLeadItem{
		ID: d.row.ID, Number: d.row.Number, Title: d.row.Title,
		ProductName: d.productName, Owner: d.owner, Repository: d.repository,
		IssueNumber: d.row.IssueNumber, HTMLURL: d.row.HTMLURL,
		Status: i.status, BoardStatusRaw: d.row.BoardStatusRaw, WaitsOn: d.waitsOn,
		Priority: i.priority, OpenedOn: d.row.OpenedOn, UpdatedOn: i.updatedOn,
		Acknowledgement: domain.ProductLeadItemClock{Bucket: i.ack.bucket, Sla: i.ack.sla},
		Resolution:      domain.ProductLeadItemClock{Bucket: i.res.bucket, Sla: i.res.sla},
	}
}

func leadTimeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

// items is GET /product-work-items/lead-dashboard/items: the open discussions that match,
// sorted, one page of them, and the number that match in all.
func (m *leadModel) items(q leadItemQuery) domain.ProductLeadItems {
	var matched []leadIssue
	for _, i := range m.open(leadApply, leadApply, q.Filter) {
		if q.matches(i) {
			matched = append(matched, i)
		}
	}
	less := func(a, b leadIssue) int { // -1 when a sorts first in ascending order
		cmpF := func(x, y float64) int {
			switch {
			case x < y:
				return -1
			case x > y:
				return 1
			}
			return 0
		}
		cmpT := func(x, y time.Time) int {
			switch {
			case x.Before(y):
				return -1
			case x.After(y):
				return 1
			}
			return 0
		}
		switch q.Sort {
		case leadSortAckPercentage:
			return cmpF(a.ack.sla.Percentage, b.ack.sla.Percentage)
		case leadSortResPercentage:
			return cmpF(a.res.sla.Percentage, b.res.sla.Percentage)
		case leadSortCreated:
			return cmpT(a.dash.row.OpenedOn, b.dash.row.OpenedOn)
		case leadSortUpdated:
			return cmpT(leadTimeOrZero(a.updatedOn), leadTimeOrZero(b.updatedOn))
		default:
			return cmpF(a.percentage, b.percentage)
		}
	}
	desc := q.Order != "asc"
	sort.SliceStable(matched, func(x, y int) bool {
		c := less(matched[x], matched[y])
		if c != 0 {
			return (c < 0) != desc
		}
		if matched[x].dash.row.Number != matched[y].dash.row.Number {
			return matched[x].dash.row.Number < matched[y].dash.row.Number
		}
		return matched[x].dash.row.ID < matched[y].dash.row.ID
	})
	out := domain.ProductLeadItems{Items: []domain.ProductLeadItem{}, Total: len(matched), Limit: q.Limit, Offset: q.Offset}
	for k := q.Offset; k < len(matched) && k < q.Offset+q.Limit; k++ {
		out.Items = append(out.Items, leadItem(matched[k]))
	}
	return out
}

// snapshotRows is one row per open discussion for today's snapshot.
func (m *leadModel) snapshotRows() []domain.ProductLeadSnapshotRow {
	out := []domain.ProductLeadSnapshotRow{}
	for _, i := range m.issues {
		if !i.dash.open {
			continue
		}
		status := i.status
		out = append(out, domain.ProductLeadSnapshotRow{
			WorkItemID: i.dash.row.ID, Priority: i.dash.row.Priority, Status: &status, WaitsOn: i.dash.waitsOn,
			AcknowledgementBucket: i.ack.bucket, ResolutionBucket: i.res.bucket, OnProductSide: i.productSide,
		})
	}
	return out
}
