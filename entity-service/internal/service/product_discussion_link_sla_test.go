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
	"errors"
	"slices"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestProductDiscussionLink_RegistersTheSLAClockAtManualRegistration(t *testing.T) {
	e := newPDEnv()
	sla := &fakeCreateSLA{}
	e.svc = WithProductDiscussionSLA(e.svc, sla)
	_, created, err := e.link(byIssue())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if !slices.Equal(sla.registered, []string{pdItem1}) {
		t.Errorf("registered clocks = %v, want [%s]", sla.registered, pdItem1)
	}
}

func TestProductDiscussionLink_SLAFailureDoesNotFailTheLink(t *testing.T) {
	e := newPDEnv()
	sla := &fakeCreateSLA{err: errors.New("boom")}
	e.svc = WithProductDiscussionSLA(e.svc, sla)
	_, created, err := e.link(byIssue())
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	if len(sla.registered) != 1 {
		t.Errorf("the engine was not called: %v", sla.registered)
	}
}

func TestProductDiscussionLink_KnownIssueRegistersNoClock(t *testing.T) {
	e := newPDEnv()
	sla := &fakeCreateSLA{}
	e.svc = WithProductDiscussionSLA(e.svc, sla)
	e.repo.linkCreated = true
	if _, _, err := e.link(domain.LinkProductDiscussionRequest{WorkItemID: pdItem1}); err != nil {
		t.Fatal(err)
	}
	if len(sla.registered) != 0 {
		t.Errorf("registered clocks = %v, want none", sla.registered)
	}
}
