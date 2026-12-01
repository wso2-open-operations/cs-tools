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

func TestClient_ListHookDeliveries(t *testing.T) {
	c, s := capture(t, 200, nil, `{"deliveries":[{"id":"1234567890123","guid":"g-1","event":"issues","action":"edited","statusCode":429,"status":"Too Many Requests","deliveredAt":"2026-11-27T10:00:00Z","redelivery":false,"repositoryId":1460909058},{"id":"2","guid":"g-2","event":"projects_v2_item","action":null,"statusCode":200,"status":"OK","deliveredAt":"2026-11-27T09:00:00Z","redelivery":true,"repositoryId":null}],"truncated":true}`)
	since := time.Date(2026, 11, 27, 5, 30, 0, 0, time.FixedZone("x", 5*3600+1800))
	got, err := c.ListHookDeliveries(context.Background(), "my org", 99, since)
	if err != nil {
		t.Fatal(err)
	}
	if s.method != "GET" || s.path != "/orgs/my%20org/hooks/99/deliveries" || s.rawQuery != "since=2026-11-27T00%3A00%3A00Z" {
		t.Fatalf("request %+v", s)
	}
	if !got.Truncated || len(got.Deliveries) != 2 {
		t.Fatalf("got %+v", got)
	}
	d := got.Deliveries[0]
	if d.ID != "1234567890123" || d.GUID != "g-1" || d.Event != "issues" || d.Action == nil || *d.Action != "edited" || d.StatusCode != 429 ||
		!d.DeliveredAt.Equal(time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)) || d.Redelivery || d.RepositoryID == nil || *d.RepositoryID != 1460909058 {
		t.Errorf("delivery = %+v", d)
	}
	if d2 := got.Deliveries[1]; d2.Action != nil || d2.RepositoryID != nil || !d2.Redelivery {
		t.Errorf("delivery 2 = %+v", d2)
	}
}

func TestClient_RedeliverHookDelivery(t *testing.T) {
	c, s := capture(t, 202, nil, ``)
	if err := c.RedeliverHookDelivery(context.Background(), "org", 7, "123/4"); err != nil {
		t.Fatal(err)
	}
	if s.method != "POST" || s.path != "/orgs/org/hooks/7/deliveries/123%2F4/attempts" {
		t.Fatalf("request %+v", s)
	}
}

func TestClient_HookDeliveries_Errors(t *testing.T) {
	for _, status := range []int{403, 404, 500} {
		c, _ := capture(t, status, nil, `{}`)
		_, err := c.ListHookDeliveries(context.Background(), "o", 1, time.Now())
		var ee *Error
		if !errors.As(err, &ee) || ee.StatusCode != status {
			t.Errorf("list %d: err = %v", status, err)
		}
		err = c.RedeliverHookDelivery(context.Background(), "o", 1, "1")
		if !errors.As(err, &ee) || ee.StatusCode != status {
			t.Errorf("redeliver %d: err = %v", status, err)
		}
	}
	c, _ := capture(t, 429, map[string]string{"Retry-After": "42"}, `{}`)
	var ee *Error
	if err := c.RedeliverHookDelivery(context.Background(), "o", 1, "1"); !errors.As(err, &ee) || ee.StatusCode != 429 || ee.RetryAfter != 42*time.Second {
		t.Errorf("429: err = %v", err)
	}
}

func TestClient_GetRepository(t *testing.T) {
	c, s := capture(t, 200, nil, `{"id":1460909058,"name":"product","topics":[],"url":"u","description":null,"forksCount":0,"stargazersCount":0,"watchersCount":0,"openIssuesCount":0}`)
	got, err := c.GetRepository(context.Background(), "org", "own", "product")
	if err != nil || got.ID != 1460909058 {
		t.Fatalf("got %+v err=%v", got, err)
	}
	if s.method != "GET" || s.path != "/orgs/org/repos/own/product" {
		t.Fatalf("request %+v", s)
	}
	c, _ = capture(t, 200, nil, `{"name":"product"}`)
	if _, err := c.GetRepository(context.Background(), "org", "own", "product"); err == nil {
		t.Error("an answer with no id must be an error")
	}
}
