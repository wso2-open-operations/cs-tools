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

package main

import (
	"strings"
	"testing"
)

// ACP_LEAN_READS is off unless it says on.
func TestACPConfigLeanReads(t *testing.T) {
	for _, tc := range []struct {
		lean, reads          string
		want, warns, refused bool
	}{
		{lean: ""},
		{lean: "", reads: "off"},
		{lean: "off", reads: "off"},
		{lean: "on", reads: "off", want: true},
		{lean: "ON", reads: "off", want: true},
		{lean: "on", want: true, warns: true},
		{lean: "true", refused: true},
		{lean: "1", reads: "off", refused: true},
	} {
		cfg, warnings, err := acpConfig(acpSettings{DryRun: true, AlertsEnabled: true, LeanReads: tc.lean, SalesEntityReads: tc.reads})
		if (err != nil) != tc.refused {
			t.Errorf("%+v: err = %v", tc, err)
			continue
		}
		warned := strings.Contains(strings.Join(warnings, " "), "ACP_LEAN_READS")
		if err == nil && (cfg.LeanReads != tc.want || warned != tc.warns) {
			t.Errorf("%+v: LeanReads = %v, warned = %v", tc, cfg.LeanReads, warned)
		}
	}
}

func TestReadACPSettingsLeanReads(t *testing.T) {
	t.Setenv("ACP_LEAN_READS", " on ")
	if got := readACPSettings(true, "", nil).LeanReads; got != "on" {
		t.Errorf("LeanReads = %q", got)
	}
}
