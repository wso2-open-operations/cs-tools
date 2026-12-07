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
	"slices"
	"testing"
)

// A tryout of a rota task sends every email to the task's debug list, never
// to the rota; every other run keeps ROTA_REMINDER_REDIRECT_TO.
func TestRotaRedirect(t *testing.T) {
	debug := []string{"debug@example.com"}
	configured := []string{"inbox@example.com"}
	for _, c := range []struct {
		name, task, tryout string
		want               []string
	}{
		{"tryout of this task", "rota_monday_reminder", "rota_monday_reminder", debug},
		{"tryout with spaces", "rota_monday_reminder", " rota_monday_reminder ", debug},
		{"tryout of another task", "rota_monday_reminder", "rota_weekday_reminder", configured},
		{"no tryout", "rota_monday_reminder", "", configured},
	} {
		if got := rotaRedirect(c.task, c.tryout, debug, configured); !slices.Equal(got, c.want) {
			t.Errorf("%s: rotaRedirect = %v, want %v", c.name, got, c.want)
		}
	}
	// No redirect configured and no tryout: the real rota, as before.
	if got := rotaRedirect("rota_monday_reminder", "", debug, nil); len(got) != 0 {
		t.Errorf("no tryout, nothing configured: rotaRedirect = %v, want none", got)
	}
}
