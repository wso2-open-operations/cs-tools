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

package handler

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestWithStaffServiceRequestsOnProject(t *testing.T) {
	tests := []struct {
		name      string
		project   string
		wantHasSr bool
	}{
		{"subscription", `{"id":"p1","subscriptionType":"subscription","hasSr":false}`, true},
		{"cloud support without a PDP subscription", `{"id":"p1","subscriptionType":"cloud_support","hasSr":false}`, true},
		{"managed cloud", `{"id":"p1","subscriptionType":"managed_cloud_subscription","hasSr":true}`, true},
		{"cloud evaluation support", `{"id":"p1","subscriptionType":"cloud_evaluation_support","hasSr":false}`, true},
		{"another type keeps its own answer", `{"id":"p1","subscriptionType":"evaluation_subscription","hasSr":false}`, false},
		{"platformer subscription keeps its own answer", `{"id":"p1","subscriptionType":"platformer_subscription","hasSr":false}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got struct {
				ID    string `json:"id"`
				HasSr bool   `json:"hasSr"`
			}
			if err := json.Unmarshal(withStaffServiceRequestsOnProject([]byte(tt.project)), &got); err != nil {
				t.Fatal(err)
			}
			if got.HasSr != tt.wantHasSr || got.ID != "p1" {
				t.Fatalf("got %+v, want hasSr %v and the other fields kept", got, tt.wantHasSr)
			}
		})
	}
}

func TestWithStaffServiceRequestsOnMetadata(t *testing.T) {
	type features struct {
		HasServiceRequestReadAccess  bool     `json:"hasServiceRequestReadAccess"`
		HasServiceRequestWriteAccess bool     `json:"hasServiceRequestWriteAccess"`
		SrProductCategories          []string `json:"srProductCategories"`
		HasSraReadAccess             bool     `json:"hasSraReadAccess"`
	}
	tests := []struct {
		name     string
		metadata string
		want     features
	}{
		{
			name:     "cloud support: access, and CDP added to PDP",
			metadata: `{"caseStates":[],"features":{"projectType":{"id":"t1","name":"Cloud Support"},"hasServiceRequestReadAccess":false,"hasServiceRequestWriteAccess":false,"srProductCategories":["pdp"],"hasSraReadAccess":true}}`,
			want:     features{true, true, []string{"pdp", "cl"}, true},
		},
		{
			name:     "managed cloud: CDP added to MS and PC",
			metadata: `{"features":{"projectType":{"name":"Managed Cloud Subscription"},"hasServiceRequestReadAccess":true,"hasServiceRequestWriteAccess":true,"srProductCategories":["ms","pc"]}}`,
			want:     features{true, true, []string{"ms", "pc", "cl"}, false},
		},
		{
			name:     "cloud evaluation support: access, and CDP added to PDP",
			metadata: `{"features":{"projectType":{"name":"Cloud Evaluation Support"},"hasServiceRequestReadAccess":false,"hasServiceRequestWriteAccess":false,"srProductCategories":["pdp"]}}`,
			want:     features{true, true, []string{"pdp", "cl"}, false},
		},
		{
			name:     "subscription: access, no category limit to extend",
			metadata: `{"features":{"projectType":{"name":"Subscription"},"hasServiceRequestReadAccess":false,"hasServiceRequestWriteAccess":false}}`,
			want:     features{true, true, nil, false},
		},
		{
			name:     "CDP already allowed is not added twice",
			metadata: `{"features":{"projectType":{"name":"Cloud Support"},"srProductCategories":["pdp","cl"]}}`,
			want:     features{true, true, []string{"pdp", "cl"}, false},
		},
		{
			name:     "another type is unchanged",
			metadata: `{"features":{"projectType":{"name":"Evaluation Subscription"},"hasServiceRequestReadAccess":false,"srProductCategories":["pdp"]}}`,
			want:     features{false, false, []string{"pdp"}, false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got struct {
				Features features `json:"features"`
			}
			if err := json.Unmarshal(withStaffServiceRequestsOnMetadata([]byte(tt.metadata)), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Features, tt.want) {
				t.Fatalf("features = %+v, want %+v", got.Features, tt.want)
			}
		})
	}
}

func TestWithStaffServiceRequestsLeavesOtherBodiesUnchanged(t *testing.T) {
	for _, body := range []string{`not json`, `[1,2]`, `{"srProductCategories":["ms","pc"]}`, `{"features":"x"}`} {
		if got := string(withStaffServiceRequestsOnMetadata([]byte(body))); got != body {
			t.Errorf("metadata %q became %q", body, got)
		}
		if got := string(withStaffServiceRequestsOnProject([]byte(body))); got != body {
			t.Errorf("project %q became %q", body, got)
		}
	}
}
