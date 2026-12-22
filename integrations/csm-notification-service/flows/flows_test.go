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

package flows

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadCaseGitIssues_TheShippedFile(t *testing.T) {
	c, err := LoadCaseGitIssues()
	if err != nil {
		t.Fatalf("LoadCaseGitIssues: %v", err)
	}
	// P0 to P3 can start it; which of P1-P3 actually call is the saved
	// settings' choice (smegitissue.priorityOn), P0 always.
	for _, p := range []string{"P0", " p0 ", "P1", "P2", "P3"} {
		if !c.Matches(p) {
			t.Fatalf("%q must be able to start the flow", p)
		}
	}
	if c.Matches("") || c.Matches("P4") {
		t.Fatal("only P0 to P3 may start the flow")
	}
	want := []time.Duration{10 * time.Minute, 20 * time.Minute, 30 * time.Minute}
	if got := c.Schedule.CallTimes(); !slices.Equal(got, want) {
		t.Fatalf("call times = %v, want %v", got, want)
	}
	if c.Observe.CheckEvery.D() != time.Minute {
		t.Fatalf("checkEvery = %v", c.Observe.CheckEvery.D())
	}
}

func TestLoadCaseGitIssues_RefusesUnknownKeysAndBadRules(t *testing.T) {
	good := string(smeFlowYAML)
	for name, raw := range map[string]string{
		"unknown key":                  strings.Replace(good, "  caseGitIssues:\n", "  caseGitIssues:\n    surprise: true\n", 1),
		"a priority that is not P0-P3": strings.Replace(good, "priority: [P0, P1, P2, P3]", "priority: [P0, P9]", 1),
		"no priority":                  strings.Replace(good, "priority: [P0, P1, P2, P3]", "priority: []", 1),
		"schedule off limits":          strings.Replace(good, "interval: 10m\n", "interval: 90m\n", 1),
		"not three levels":             strings.Replace(good, "rounds: 3\n", "rounds: 2\n", 1),
		"channel not allowed":          strings.Replace(good, "channel: log\n", "channel: sms\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := loadCaseGitIssues([]byte(raw)); err == nil {
				t.Fatal("loaded; want an error")
			}
		})
	}
}

func TestEffective_KeepsSavedValuesInsideTheLimitsOnly(t *testing.T) {
	c, err := LoadCaseGitIssues()
	if err != nil {
		t.Fatal(err)
	}
	saved := Schedule{InitialWait: Duration(5 * time.Minute), Interval: Duration(15 * time.Minute), Rounds: 3}
	got, ch, ignored := c.Effective(saved, "both")
	if got != saved || ch != "both" || len(ignored) != 0 {
		t.Fatalf("within limits: %+v %q %v", got, ch, ignored)
	}
	// Rounds is no setting: one round per level, L1, L2 and L3, whatever an
	// older saved row (or none) says.
	for _, rounds := range []int{0, 2, 10} {
		got, _, ignored = c.Effective(Schedule{InitialWait: Duration(5 * time.Minute), Interval: Duration(15 * time.Minute), Rounds: rounds}, "both")
		if got.Rounds != 3 || got.InitialWait.D() != 5*time.Minute || got.Interval.D() != 15*time.Minute || len(ignored) != 0 {
			t.Fatalf("saved rounds %d: %+v %v", rounds, got, ignored)
		}
	}
	got, ch, ignored = c.Effective(Schedule{InitialWait: Duration(2 * time.Hour), Interval: Duration(time.Minute), Rounds: 3}, "sms")
	if got != c.Schedule || ch != c.Calls.Channel || !slices.Equal(ignored, []string{"schedule", "channel"}) {
		t.Fatalf("outside limits: %+v %q %v", got, ch, ignored)
	}
}

// The schema documents the decoder: every flow section the decoder reads is
// a property of the schema's flow, and the other way round.
func TestSchemaMatchesTheDecoder(t *testing.T) {
	var s struct {
		Required []string `json:"required"`
		Defs     struct {
			Flow struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"flow"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(Schema(), &s); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	var fromSchema []string
	for k := range s.Defs.Flow.Properties {
		fromSchema = append(fromSchema, k)
	}
	var fromGo []string
	ft := reflect.TypeOf(Flow{})
	for i := 0; i < ft.NumField(); i++ {
		fromGo = append(fromGo, strings.Split(ft.Field(i).Tag.Get("yaml"), ",")[0])
	}
	slices.Sort(fromSchema)
	slices.Sort(fromGo)
	if !slices.Equal(fromSchema, fromGo) {
		t.Fatalf("schema flow properties %v, decoder fields %v", fromSchema, fromGo)
	}
	if !slices.Equal(s.Required, []string{"family", "version", "flows"}) {
		t.Fatalf("schema required = %v", s.Required)
	}
}
