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

// Package flows holds the scheduled call alert flow files (*.flow.yaml), one
// per alert family, embedded at build time, and decodes them with unknown
// keys refused. alert-flow.schema.json documents their shape; a test keeps
// the two in step.
package flows

import (
	"bytes"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed sme.flow.yaml
var smeFlowYAML []byte

//go:embed alert-flow.schema.json
var schemaJSON []byte

// Schema returns alert-flow.schema.json.
func Schema() []byte { return schemaJSON }

// Duration is a YAML duration such as "10m".
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(strings.TrimSpace(n.Value))
	if err != nil {
		return fmt.Errorf("flows: %q is not a duration: %w", n.Value, err)
	}
	*d = Duration(v)
	return nil
}

// D is the duration as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// File is one *.flow.yaml.
type File struct {
	Family      string          `yaml:"family"`
	Version     int             `yaml:"version"`
	WorkbookTab string          `yaml:"workbookTab"`
	Flows       map[string]Flow `yaml:"flows"`
}

// Flow is one scheduled call alert flow.
type Flow struct {
	Title    string   `yaml:"title"`
	Owner    string   `yaml:"owner"`
	Trigger  Trigger  `yaml:"trigger"`
	Schedule Schedule `yaml:"schedule"`
	Calls    Calls    `yaml:"calls"`
	Observe  Observe  `yaml:"observe"`
	Records  Records  `yaml:"records"`
	Settings Settings `yaml:"settings"`
}

// Trigger is what starts the flow.
type Trigger struct {
	Event   string `yaml:"event"`
	Topic   string `yaml:"topic"`
	When    When   `yaml:"when"`
	DedupBy string `yaml:"dedupBy"`
}

// When narrows the trigger.
type When struct {
	Priority []string `yaml:"priority"`
}

// Schedule is when each round fires: initialWait after the trigger, then
// every interval, rounds times in all. For caseGitIssues a round is a level
// of the SME roster (L1, L2, L3), so rounds is fixed at 3 and no setting.
type Schedule struct {
	InitialWait Duration `yaml:"initialWait"`
	Interval    Duration `yaml:"interval"`
	Rounds      int      `yaml:"rounds"`
}

// Calls is who each round calls and how.
type Calls struct {
	Who      string   `yaml:"who"`
	Team     string   `yaml:"team"`
	Resolve  []string `yaml:"resolve"`
	IfNone   string   `yaml:"ifNone"`
	Together bool     `yaml:"together"`
	Channel  string   `yaml:"channel"`
}

// Observe is how the responders are watched.
type Observe struct {
	CheckEvery     Duration    `yaml:"checkEvery"`
	StopWhen       []yaml.Node `yaml:"stopWhen"`
	AfterLastRound string      `yaml:"afterLastRound"`
}

// Records is what is written about the flow.
type Records struct {
	CaseWorkNote []string `yaml:"caseWorkNote"`
}

// Settings are the only values that may be changed outside the file.
type Settings struct {
	Enabled     *EnabledSetting `yaml:"enabled"`
	Channel     *ChannelSetting `yaml:"channel"`
	InitialWait *DurationLimit  `yaml:"schedule.initialWait"`
	Interval    *DurationLimit  `yaml:"schedule.interval"`
	// Rounds is unused by caseGitIssues (one round per level); kept so a
	// flow with a rounds limit still decodes.
	Rounds *IntLimit `yaml:"schedule.rounds"`
}

// EnabledSetting is the on/off default.
type EnabledSetting struct {
	Default bool `yaml:"default"`
}

// ChannelSetting lists the channels a setting may choose.
type ChannelSetting struct {
	Allowed []string `yaml:"allowed"`
}

// DurationLimit is a duration setting's range.
type DurationLimit struct {
	Min Duration `yaml:"min"`
	Max Duration `yaml:"max"`
}

// IntLimit is a number setting's range.
type IntLimit struct {
	Min int `yaml:"min"`
	Max int `yaml:"max"`
}

func decode(raw []byte) (File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("flows: decode: %w", err)
	}
	return f, nil
}

// CaseGitIssues is the SME flow for a Git issue opened from a CRE case.
type CaseGitIssues struct{ Flow }

// CaseGitIssueLevels is how many rounds a case Git issue's calls have: one
// per level of the SME roster, L1, L2 and L3.
const CaseGitIssueLevels = 3

// LoadCaseGitIssues reads sme.flow.yaml's caseGitIssues flow and checks it.
func LoadCaseGitIssues() (CaseGitIssues, error) {
	return loadCaseGitIssues(smeFlowYAML)
}

func loadCaseGitIssues(raw []byte) (CaseGitIssues, error) {
	f, err := decode(raw)
	if err != nil {
		return CaseGitIssues{}, err
	}
	if f.Family != "SME" {
		return CaseGitIssues{}, fmt.Errorf("flows: sme.flow.yaml has family %q", f.Family)
	}
	fl, ok := f.Flows["caseGitIssues"]
	if !ok {
		return CaseGitIssues{}, fmt.Errorf("flows: sme.flow.yaml has no caseGitIssues flow")
	}
	c := CaseGitIssues{fl}
	if err := c.validate(); err != nil {
		return CaseGitIssues{}, err
	}
	return c, nil
}

func (c CaseGitIssues) validate() error {
	s := c.Settings
	switch {
	case c.Trigger.Event != "case.github_issue_opened":
		return fmt.Errorf("flows: caseGitIssues.trigger.event must be case.github_issue_opened")
	case len(c.Trigger.When.Priority) == 0:
		return fmt.Errorf("flows: caseGitIssues.trigger.when.priority must name at least one priority")
	case s.InitialWait == nil || s.Interval == nil || s.Channel == nil:
		return fmt.Errorf("flows: caseGitIssues.settings must give limits for the timing and the channels")
	case s.Rounds != nil:
		return fmt.Errorf("flows: caseGitIssues.settings must not give schedule.rounds: one round per level, L1-L3")
	case c.Schedule.Rounds != CaseGitIssueLevels:
		return fmt.Errorf("flows: caseGitIssues.schedule.rounds must be %d, one per level (L1, L2, L3)", CaseGitIssueLevels)
	case c.Observe.CheckEvery.D() < time.Second:
		return fmt.Errorf("flows: caseGitIssues.observe.checkEvery must be at least 1s")
	}
	for _, p := range c.Trigger.When.Priority {
		if !slices.Contains([]string{"P0", "P1", "P2", "P3"}, p) {
			return fmt.Errorf("flows: caseGitIssues.trigger.when.priority has %q", p)
		}
	}
	if !c.withinLimits(c.Schedule) {
		return fmt.Errorf("flows: caseGitIssues.schedule is outside its own settings limits")
	}
	if !slices.Contains(s.Channel.Allowed, c.Calls.Channel) {
		return fmt.Errorf("flows: caseGitIssues.calls.channel %q is not an allowed channel", c.Calls.Channel)
	}
	return nil
}

// Matches reports whether an issue of this priority starts the flow.
func (c CaseGitIssues) Matches(priority string) bool {
	return slices.Contains(c.Trigger.When.Priority, strings.ToUpper(strings.TrimSpace(priority)))
}

func (c CaseGitIssues) withinLimits(s Schedule) bool {
	in := func(v, lo, hi time.Duration) bool { return v >= lo && v <= hi }
	l := c.Settings
	return in(s.InitialWait.D(), l.InitialWait.Min.D(), l.InitialWait.Max.D()) &&
		in(s.Interval.D(), l.Interval.Min.D(), l.Interval.Max.D())
}

// Effective is the schedule and channel to use: the saved values when they
// are within the file's limits, else the file's own (a value outside them is
// reported, never used). Rounds is always the file's, one per level: a saved
// value (from before it stopped being a setting) is not read.
func (c CaseGitIssues) Effective(saved Schedule, channel string) (Schedule, string, []string) {
	var ignored []string
	saved.Rounds = c.Schedule.Rounds
	out := saved
	if !c.withinLimits(saved) {
		out = c.Schedule
		ignored = append(ignored, "schedule")
	}
	ch := channel
	if !slices.Contains(c.Settings.Channel.Allowed, ch) {
		ch = c.Calls.Channel
		ignored = append(ignored, "channel")
	}
	return out, ch, ignored
}

// StopsWhen reports whether observe.stopWhen lists the plain condition name
// (issueClosed, caseResolved); an allOf entry is not a plain condition.
func (c CaseGitIssues) StopsWhen(name string) bool {
	for _, n := range c.Observe.StopWhen {
		if n.Kind == yaml.ScalarNode && n.Value == name {
			return true
		}
	}
	return false
}

// CallTimes are the offsets from the trigger at which the rounds fire.
func (s Schedule) CallTimes() []time.Duration {
	out := make([]time.Duration, 0, s.Rounds)
	for i := 0; i < s.Rounds; i++ {
		out = append(out, s.InitialWait.D()+time.Duration(i)*s.Interval.D())
	}
	return out
}
