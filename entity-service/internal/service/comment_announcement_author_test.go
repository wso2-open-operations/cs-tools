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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

func TestCommentRowToDomain_AnnouncementAuthorIsSystem(t *testing.T) {
	row := repository.CommentRow{
		ID: "c1", WorkItemID: "w1", Content: "hi", CreatedOn: time.Now(),
		CreatedBy: "person@example.com", CreatedByName: "A Person",
	}

	got := commentRowToDomain(row)
	if got.CreatedBy == nil || got.CreatedBy.Email != "person@example.com" {
		t.Fatalf("a non-announcement comment must keep its author, got %+v", got.CreatedBy)
	}

	row.OnAnnouncement = true
	got = commentRowToDomain(row)
	if got.CreatedBy == nil || got.CreatedBy.Email != "system" || got.CreatedBy.Name != "System" {
		t.Fatalf("an announcement comment must be authored by system, got %+v", got.CreatedBy)
	}
}
