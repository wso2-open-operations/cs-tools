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

package engineeringentity

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestClient_GetIssueContent(t *testing.T) {
	c, s := capture(t, 200, nil, `{"body":"hello","bodyEditedOn":null,"updatedOn":"2026-11-17T05:21:00Z","authorLogin":"octo",
		"comments":[{"id":6939366954,"body":"hi","createdOn":"2026-11-17T05:20:29Z","updatedOn":"2026-11-17T05:21:00Z","editedOn":"2026-11-17T05:21:00Z","authorLogin":null}],
		"commentsTotal":3,"rateLimit":{"cost":1,"remaining":4990,"resetAt":"2026-11-17T06:00:00Z"}}`)
	got, err := c.GetIssueContent(context.Background(), "org", "own", "repo", 4, 100)
	if err != nil {
		t.Fatal(err)
	}
	if s.method != "GET" || s.path != "/orgs/org/repos/own/repo/issues/4/content" || s.rawQuery != "comments=100" {
		t.Fatalf("request %+v", s)
	}
	if got.Body == nil || *got.Body != "hello" || got.BodyEditedOn != nil || got.CommentsTotal != 3 || len(got.Comments) != 1 ||
		got.Comments[0].ID != 6939366954 || got.Comments[0].EditedOn == nil || got.Comments[0].AuthorLogin != nil ||
		got.RateLimit == nil || got.RateLimit.Remaining != 4990 || !got.UpdatedOn.Equal(time.Date(2026, 11, 17, 5, 21, 0, 0, time.UTC)) {
		t.Fatalf("got %+v", got)
	}
}

func TestClient_GetIssueContent_Errors(t *testing.T) {
	for _, tc := range []struct {
		status  int
		headers map[string]string
		retry   time.Duration
	}{
		{404, nil, 0},
		{429, map[string]string{"Retry-After": "30"}, 30 * time.Second},
		{403, nil, 0},
		{502, nil, 0},
	} {
		c, _ := capture(t, tc.status, tc.headers, `{}`)
		_, err := c.GetIssueContent(context.Background(), "o", "o", "r", 1, 100)
		var ee *Error
		if !errors.As(err, &ee) || ee.StatusCode != tc.status || ee.RetryAfter != tc.retry {
			t.Errorf("status %d: err = %#v", tc.status, err)
		}
	}
}
