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
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

const (
	closeOutageA = "4a000000-0000-0000-0000-00000000000a"
	closeOutageB = "4a000000-0000-0000-0000-00000000000b"
)

func closeOutagesRequest(state domain.IncidentState, closing ...domain.IncidentOutageClose) domain.UpdateIncidentRequest {
	return domain.UpdateIncidentRequest{State: &state, CloseOutages: closing}
}

func TestIncidentLifecycleUpdate_CloseOutagesParsed(t *testing.T) {
	end := "2026-12-01 10:30:00"
	req := closeOutagesRequest(domain.IncidentStateResolved,
		domain.IncidentOutageClose{OutageID: closeOutageA, End: &end},
		domain.IncidentOutageClose{OutageID: closeOutageB})
	u, ok, err := incidentLifecycleUpdateFromRequest(req)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if len(u.CloseOutages) != 2 {
		t.Fatalf("CloseOutages = %v", u.CloseOutages)
	}
	if u.CloseOutages[0].End == nil || u.CloseOutages[0].End.UTC().Format("2006-01-02 15:04:05") != end {
		t.Fatalf("end not parsed: %v", u.CloseOutages[0].End)
	}
	if u.CloseOutages[1].End != nil {
		t.Fatalf("an omitted end must stay nil (now), got %v", u.CloseOutages[1].End)
	}
}

func TestIncidentLifecycleUpdate_CloseOutagesRefusals(t *testing.T) {
	bad := "not a time"
	for name, tc := range map[string]struct {
		req  domain.UpdateIncidentRequest
		want string
	}{
		"state does not end the incident": {
			closeOutagesRequest(domain.IncidentStateInProgress, domain.IncidentOutageClose{OutageID: closeOutageA}),
			"closeOutages applies only",
		},
		"no state at all": {
			domain.UpdateIncidentRequest{CloseOutages: []domain.IncidentOutageClose{{OutageID: closeOutageA}}},
			"closeOutages applies only",
		},
		"not a uuid": {
			closeOutagesRequest(domain.IncidentStateClosed, domain.IncidentOutageClose{OutageID: "nope"}),
			"closeOutages.outageId",
		},
		"named twice": {
			closeOutagesRequest(domain.IncidentStateCancelled,
				domain.IncidentOutageClose{OutageID: closeOutageA},
				domain.IncidentOutageClose{OutageID: strings.ToUpper(closeOutageA)}),
			"more than once",
		},
		"bad end": {
			closeOutagesRequest(domain.IncidentStateResolved, domain.IncidentOutageClose{OutageID: closeOutageA, End: &bad}),
			"closeOutages.end",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := incidentLifecycleUpdateFromRequest(tc.req)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestIncidentStateEnds(t *testing.T) {
	for state, want := range map[domain.IncidentState]bool{
		domain.IncidentStateNew: false, domain.IncidentStateInProgress: false, domain.IncidentStateOnHold: false,
		domain.IncidentStateResolved: true, domain.IncidentStateClosed: true, domain.IncidentStateCancelled: true,
	} {
		if state.Ends() != want {
			t.Errorf("%s.Ends() = %v, want %v", state, state.Ends(), want)
		}
	}
}
