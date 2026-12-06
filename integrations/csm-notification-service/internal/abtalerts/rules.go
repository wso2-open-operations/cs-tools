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

// Package abtalerts decides which ABT case alert rules an alert matches.
//
// A rule, saved in CSM Portal and stored by entity-service, names ABT teams,
// the alerts it takes (each with its own severities and SLA levels) and one
// Google Chat webhook. Each matching alert posts one extra card to the rule's
// space.
//
// This package only matches. Its webhook URLs go to
// notifications.GoogleChatClient, so routing stays in webhookURLFor.
package abtalerts

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// AudiencePrefix namespaces a rule's Chat audience, so it can never collide
// with a GOOGLE_CHAT_SPACES audience or a team's own space of the same name.
const AudiencePrefix = "abt-alert/"

// Kind is an alert a rule can take. The values are the ones entity-service
// stores and returns.
type Kind string

const (
	KindCaseNew             Kind = "case_new"
	KindCaseWoW             Kind = "case_wow"
	KindCaseSeverityChanged Kind = "case_severity_changed"
	KindCaseSLA             Kind = "case_sla"
	KindSecurityReportNew   Kind = "security_report_new"
	KindSecurityReportWoW   Kind = "security_report_wow"
	KindSecurityReportSLA   Kind = "security_report_sla"
	KindEscalation          Kind = "escalation"
)

var knownKinds = map[Kind]bool{
	KindCaseNew: true, KindCaseWoW: true, KindCaseSeverityChanged: true, KindCaseSLA: true,
	KindSecurityReportNew: true, KindSecurityReportWoW: true, KindSecurityReportSLA: true,
	KindEscalation: true,
}

// hasSeverity reports whether a rule's severities filter kind: case alerts
// only. Security reports carry no severity, and escalations post at any.
func hasSeverity(kind Kind) bool { return strings.HasPrefix(string(kind), "case_") }

func isSLA(kind Kind) bool { return kind == KindCaseSLA || kind == KindSecurityReportSLA }

// Option is one alert a rule takes. Severities (empty is every severity)
// apply to case alerts; SLALevels to SLA alerts.
type Option struct {
	Kind       string
	Severities []string
	SLALevels  []int
}

// Rule is one saved rule, as entity-service's runtime endpoint returns it.
type Rule struct {
	ID string
	// Name is the space's ABT as CSM Portal shows it ("Draco", "All ABT
	// teams"), for logs.
	Name  string
	Teams []string
	// NoABT marks a "No ABT assigned" rule: it takes only the alerts of cases
	// with no team, and its Teams are ignored.
	NoABT      bool
	Options    []Option
	WebhookURL string
}

// NoABTLabel names the "No ABT assigned" scope: a no-ABT rule's space in
// logs, and the team line of an ABT card for a case with no team.
const NoABTLabel = "No ABT assigned"

// EngineSLALevels are the SLA levels the SLA engine alerts at for every case
// (its tierSequence). Any other level a rule lists is a custom level, which
// slaengine's ABT level checker posts (CustomLevels).
var EngineSLALevels = []int{50, 75, 100}

// IsCustomSLALevel reports whether level is one the SLA engine does not
// alert at on its own, within 1..99.
func IsCustomSLALevel(level int) bool {
	return level > 0 && level < 100 && !slices.Contains(EngineSLALevels, level)
}

// Alert is what happened, for matching. Severity and OldSeverity are raw
// ("HIGH") or S0..S4 codes, "" when unknown; OldSeverity is set for a severity
// change only. SLALevel (50, 75, 100, or a custom level) is set for an SLA
// alert only. Team is the case's ABT (CRE team) name, "" when it has none or
// it is unknown; NoABT is set only when entity-service confirmed the case's
// account has no CRE team, the one case a "No ABT assigned" rule takes. An
// empty Team without NoABT matches no rule.
type Alert struct {
	Team        string
	NoABT       bool
	Kind        Kind
	Severity    string
	OldSeverity string
	SLALevel    int
}

type compiledOption struct {
	severities map[string]bool
	levels     map[int]bool
}

type compiledRule struct {
	audience string
	teams    map[string]bool
	// noABT: the rule takes only alerts with no team (teams is empty).
	noABT   bool
	options map[Kind]compiledOption
}

// takesTeam reports whether the rule takes an alert of team (normalized): a
// no-ABT rule only an empty team confirmed as none (noABT), any other rule
// only a team it lists. An empty team not confirmed as none is unknown and
// matches nothing.
func (r compiledRule) takesTeam(team string, noABT bool) bool {
	if team == "" {
		return r.noABT && noABT
	}
	return r.teams[team]
}

// Set is an immutable, matchable set of rules. Build one with NewSet.
type Set struct {
	rules  []compiledRule
	spaces map[string][]string
	// hasCustom is whether any rule's SLA option lists a custom level.
	hasCustom bool
	// labels names each audience's rules for logs (Space).
	labels map[string][]string
	// skipped is each rule NewSet left out, with why, for the load's log.
	skipped []string
}

// AudienceFor is the audience of the Chat space webhookURL posts to: a
// fingerprint of its host and path (".../spaces/<space>/messages"). It does not
// depend on which rules point there, so deleting a rule cannot strand a retry's
// claim, and webhooks of one space (any key, token or query order) share it.
// The fingerprint cannot be turned back into the URL, so it is safe to log.
func AudienceFor(webhookURL string) string {
	key := strings.TrimSpace(webhookURL)
	if u, err := url.Parse(key); err == nil && u.Host != "" {
		key = strings.ToLower(u.Host) + u.EscapedPath()
	}
	sum := sha256.Sum256([]byte(key))
	return AudiencePrefix + hex.EncodeToString(sum[:6])
}

// isChatWebhook reports whether raw is an https URL on Google Chat's host.
// entity-service checks this on save; this second check keeps a bad row from
// sending a card, with its case details, anywhere else.
func isChatWebhook(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" &&
		strings.EqualFold(u.Hostname(), chatWebhookHost) && u.Port() == ""
}

const chatWebhookHost = "chat.googleapis.com"

// NewSet compiles rules for matching. A rule with no id or known option, with
// no team unless it is a no-ABT rule, or whose webhook is not a Google Chat one
// (isChatWebhook), is skipped, as is an SLA option with no level. A no-ABT
// rule's teams are ignored: it is the scope CRE chose, and taking listed teams
// too would give their cases a second card. Rules sharing a space share its audience
// (AudienceFor), so a space gets one card per alert.
func NewSet(rules []Rule) *Set {
	sorted := slices.Clone(rules)
	slices.SortFunc(sorted, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })

	set := &Set{spaces: map[string][]string{}, labels: map[string][]string{}}
	for _, r := range sorted {
		id := strings.TrimSpace(r.ID)
		webhook := strings.TrimSpace(r.WebhookURL)
		if id == "" {
			set.skipped = append(set.skipped, "a rule with no id")
			continue
		}
		if !isChatWebhook(webhook) {
			set.skipped = append(set.skipped, id+": webhook is not https on chat.googleapis.com")
			continue
		}
		cr := compiledRule{teams: map[string]bool{}, noABT: r.NoABT, options: map[Kind]compiledOption{}}
		for _, t := range r.Teams {
			if t = normalizeTeam(t); t != "" && !cr.noABT {
				cr.teams[t] = true
			}
		}
		for _, o := range r.Options {
			kind := Kind(strings.ToLower(strings.TrimSpace(o.Kind)))
			if !knownKinds[kind] {
				continue
			}
			co := compiledOption{severities: map[string]bool{}, levels: map[int]bool{}}
			for _, sev := range o.Severities {
				if sev = strings.ToUpper(strings.TrimSpace(sev)); isSeverityCode(sev) {
					co.severities[sev] = true
				}
			}
			for _, l := range o.SLALevels {
				if l > 0 && l <= 100 {
					co.levels[l] = true
				}
			}
			if isSLA(kind) && len(co.levels) == 0 {
				continue
			}
			for l := range co.levels {
				if IsCustomSLALevel(l) {
					set.hasCustom = true
				}
			}
			cr.options[kind] = co
		}
		if (len(cr.teams) == 0 && !cr.noABT) || len(cr.options) == 0 {
			set.skipped = append(set.skipped, id+": no team, or no alert it can post")
			continue
		}
		cr.audience = AudienceFor(webhook)
		set.labels[cr.audience] = append(set.labels[cr.audience], ruleLabel(r.Name, id, cr.noABT))
		// Every webhook of a space, in rule id order: a card goes through
		// the first and falls back to the next when one is revoked.
		if !slices.Contains(set.spaces[cr.audience], webhook) {
			set.spaces[cr.audience] = append(set.spaces[cr.audience], webhook)
		}
		set.rules = append(set.rules, cr)
	}
	return set
}

// ruleLabel is how a rule is named in logs: its ABT (NoABTLabel for an
// unnamed no-ABT rule) and the start of its id, which CSM Portal's address
// for the space ends with.
func ruleLabel(name, id string, noABT bool) string {
	short := id
	if len(short) > 8 {
		short = short[:8]
	}
	if name = strings.TrimSpace(name); name == "" {
		name = "space"
		if noABT {
			name = NoABTLabel
		}
	}
	return name + " (rule " + short + ")"
}

// Space names an audience's rules for a log line ("Draco (rule 7888b025)"),
// so a failing space can be found in CSM Portal; "" when unknown.
func (s *Set) Space(audience string) string {
	if s == nil {
		return ""
	}
	return strings.Join(s.labels[audience], ", ")
}

// LoadSummary describes the set for the rules refresh's log: rules kept,
// spaces, whether any custom level is saved, and the rules left out with why.
func (s *Set) LoadSummary() (rules, spaces int, customLevels bool, skipped []string) {
	if s == nil {
		return 0, 0, false, nil
	}
	return len(s.rules), len(s.spaces), s.hasCustom, s.skipped
}

// Spaces returns each audience's webhook URLs, the first to try first, for
// notifications.GoogleChatClient.SetABTAlertSpaces. The URLs are credentials:
// never log the map.
func (s *Set) Spaces() map[string][]string {
	if s == nil {
		return map[string][]string{}
	}
	return s.spaces
}

// Match returns the sorted, distinct audiences of the rules that take a, or
// nil. An alert with no team matches only no-ABT rules, and only when
// a.NoABT confirms it has none; one with a team never does (takesTeam). An unknown severity passes any filter, so an alert is never dropped for
// a value the publisher did not send. A severity change passes when its old or
// its new severity is in the filter.
func (s *Set) Match(a Alert) []string {
	if s == nil {
		return nil
	}
	team := normalizeTeam(a.Team)
	sev, old := SeverityCode(a.Severity), SeverityCode(a.OldSeverity)
	var audiences []string
	for _, r := range s.rules {
		o, ok := r.options[a.Kind]
		if !r.takesTeam(team, a.NoABT) || !ok {
			continue
		}
		if hasSeverity(a.Kind) && len(o.severities) > 0 && !severityPasses(o.severities, a.Kind, sev, old) {
			continue
		}
		if isSLA(a.Kind) && !o.levels[a.SLALevel] {
			continue
		}
		if !slices.Contains(audiences, r.audience) {
			audiences = append(audiences, r.audience)
		}
	}
	slices.Sort(audiences)
	return audiences
}

// CustomLevels returns the sorted, distinct custom SLA levels
// (IsCustomSLALevel) of the rules that take a's team (takesTeam: no team
// only no-ABT rules, with a.NoABT), kind and severity, or nil. a.SLALevel is
// ignored. The level checker uses it once a clock's lookup has named its team.
func (s *Set) CustomLevels(a Alert) []int {
	if s == nil || !isSLA(a.Kind) {
		return nil
	}
	team := normalizeTeam(a.Team)
	sev := SeverityCode(a.Severity)
	var levels []int
	for _, r := range s.rules {
		o, ok := r.options[a.Kind]
		if !r.takesTeam(team, a.NoABT) || !ok {
			continue
		}
		if hasSeverity(a.Kind) && len(o.severities) > 0 && !severityPasses(o.severities, a.Kind, sev, "") {
			continue
		}
		for l := range o.levels {
			if IsCustomSLALevel(l) && !slices.Contains(levels, l) {
				levels = append(levels, l)
			}
		}
	}
	slices.Sort(levels)
	return levels
}

// CustomLevelsAnyTeam is CustomLevels for an alert whose team is not known
// yet: the custom levels of every rule that takes a's kind and severity,
// whatever its team. The level checker uses it to pick clocks before their
// clock-state lookup, which alone tells their ABT (a registered team may have
// moved). A clock gets nil when no space picks a custom level for its
// kind and severity, which lets the checker skip it without asking
// entity-service anything. a.Team, a.NoABT and a.SLALevel are ignored.
func (s *Set) CustomLevelsAnyTeam(a Alert) []int {
	if s == nil || !isSLA(a.Kind) {
		return nil
	}
	sev := SeverityCode(a.Severity)
	var levels []int
	for _, r := range s.rules {
		o, ok := r.options[a.Kind]
		if !ok {
			continue
		}
		if hasSeverity(a.Kind) && len(o.severities) > 0 && !severityPasses(o.severities, a.Kind, sev, "") {
			continue
		}
		for l := range o.levels {
			if IsCustomSLALevel(l) && !slices.Contains(levels, l) {
				levels = append(levels, l)
			}
		}
	}
	slices.Sort(levels)
	return levels
}

func severityPasses(filter map[string]bool, kind Kind, sev, old string) bool {
	if kind == KindCaseSeverityChanged {
		return (sev == "" && old == "") || filter[sev] || filter[old]
	}
	return sev == "" || filter[sev]
}

// Store holds the current Set; the refresh loop replaces it while handlers
// match against it.
type Store struct {
	set atomic.Pointer[Set]
	// loaded is set by the first Replace; until then a Match logs, at most
	// once per notLoadedLogEvery (lastNotLoadedLog, unix nanoseconds), that
	// ABT cards are skipped, so a failed first load is not silent.
	loaded           atomic.Bool
	lastNotLoadedLog atomic.Int64
}

// notLoadedLogEvery spaces the "not loaded yet" log while rules never loaded.
const notLoadedLogEvery = 10 * time.Minute

// Replace swaps in set. A nil set clears every rule.
func (st *Store) Replace(set *Set) {
	st.set.Store(set)
	st.loaded.Store(true)
}

// Match matches against the current Set; nil before the first Replace.
func (st *Store) Match(a Alert) []string {
	if st == nil {
		return nil
	}
	st.noteNotLoaded()
	return st.set.Load().Match(a)
}

// noteNotLoaded logs, rate-limited, that a card was matched before the rules
// ever loaded, so no ABT card went out for it.
func (st *Store) noteNotLoaded() {
	if st.loaded.Load() {
		return
	}
	now := time.Now().UnixNano()
	last := st.lastNotLoadedLog.Load()
	if last != 0 && now-last < int64(notLoadedLogEvery) {
		return
	}
	if st.lastNotLoadedLog.CompareAndSwap(last, now) {
		slog.Info("abtalerts: abt case alert rules not loaded yet; ABT cards skipped")
	}
}

// HasCustomLevels reports whether any rule picks a custom SLA level, so the
// level checker can skip a run without reading a clock.
func (s *Set) HasCustomLevels() bool {
	return s != nil && s.hasCustom
}

// Space reads the current Set (see Set.Space).
func (st *Store) Space(audience string) string {
	if st == nil {
		return ""
	}
	return st.set.Load().Space(audience)
}

// CustomLevelsAnyTeam reads the current Set (see Set.CustomLevelsAnyTeam);
// nil before the first Replace.
func (st *Store) CustomLevelsAnyTeam(a Alert) []int {
	if st == nil {
		return nil
	}
	return st.set.Load().CustomLevelsAnyTeam(a)
}

// HasCustomLevels reads the current Set; false before the first Replace.
func (st *Store) HasCustomLevels() bool {
	return st != nil && st.set.Load().HasCustomLevels()
}

// CustomLevels reads the current Set (see Set.CustomLevels); nil before the
// first Replace.
func (st *Store) CustomLevels(a Alert) []int {
	if st == nil {
		return nil
	}
	return st.set.Load().CustomLevels(a)
}

// severityCodes maps the raw severities case.* events and SLA clocks carry to
// the S0..S4 codes a rule stores.
var severityCodes = map[string]string{
	"CATASTROPHIC": "S0",
	"CRITICAL":     "S1",
	"HIGH":         "S2",
	"MEDIUM":       "S3",
	"LOW":          "S4",
}

// NotACase reports whether caseType (raw uppercase, as on case events) is an
// engagement, service request or announcement, which no rule takes. An empty
// type, from an older publisher, counts as a case.
func NotACase(caseType string) bool {
	return slices.Contains(NonCaseTypes(), caseType)
}

// NonCaseTypes lists the types NotACase refuses. dispatch's Incident Monitor
// list must hold the same ones; a test checks that they agree.
func NonCaseTypes() []string {
	return []string{"ENGAGEMENT", "SERVICE_REQUEST", "ANNOUNCEMENT"}
}

// SeverityCode returns the S0..S4 code for a raw severity (case-insensitive),
// passes an S0..S4 code through, and returns "" for anything else.
func SeverityCode(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	if code, ok := severityCodes[raw]; ok {
		return code
	}
	if isSeverityCode(raw) {
		return raw
	}
	return ""
}

func isSeverityCode(s string) bool {
	return len(s) == 2 && s[0] == 'S' && s[1] >= '0' && s[1] <= '4'
}

func normalizeTeam(team string) string {
	return strings.ToLower(strings.TrimSpace(team))
}

// ResolveTeam is the team an event's ABT match goes by: abtTeam (entity-service's
// ABT field, filled from its database when the case view left the team out)
// when set, else team (the field an older entity-service sends). noABT is
// passed through only with no team: a non-empty team is never a no-ABT match.
func ResolveTeam(abtTeam, team string, noABT bool) (string, bool) {
	if t := strings.TrimSpace(abtTeam); t != "" {
		return t, false
	}
	if t := strings.TrimSpace(team); t != "" {
		return t, false
	}
	return "", noABT
}
