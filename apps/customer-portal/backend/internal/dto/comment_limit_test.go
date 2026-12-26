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

package dto

import (
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
)

func TestBuildEntitySearchCommentsRequest_NegativeOffsetClamped(t *testing.T) {
	got := BuildEntitySearchCommentsRequest(CommentSearchRequest{
		ReferenceID:   "00000000-0000-0000-0000-000000000000",
		ReferenceType: "case",
		Pagination:    entity.Pagination{Limit: 10, Offset: -3},
	})
	if got.Pagination.Offset != 0 {
		t.Fatalf("offset = %d, want 0", got.Pagination.Offset)
	}
}

func TestBuildEntitySearchCommentsRequest_LimitClamp(t *testing.T) {
	cases := []struct {
		name      string
		in        int
		wantLimit int
	}{
		{"above max is clamped", 200, MaxEntityCommentSearchLimit},
		{"just above max is clamped", 51, MaxEntityCommentSearchLimit},
		{"at max unchanged", 50, 50},
		{"below max unchanged", 20, 20},
		{"missing limit left for entity default", 0, 0},
		{"negative limit clamped to zero", -5, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildEntitySearchCommentsRequest(CommentSearchRequest{
				ReferenceID:   "00000000-0000-0000-0000-000000000000",
				ReferenceType: "case",
				Pagination:    entity.Pagination{Limit: tc.in, Offset: 7},
			})
			if got.Pagination.Limit != tc.wantLimit {
				t.Fatalf("limit = %d, want %d", got.Pagination.Limit, tc.wantLimit)
			}
			if got.Pagination.Offset != 7 {
				t.Fatalf("offset = %d, want 7", got.Pagination.Offset)
			}
		})
	}
}
