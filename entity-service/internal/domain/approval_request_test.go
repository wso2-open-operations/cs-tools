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

package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBannerContentHash(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	base := BannerContentHash("<p>hi</p>", true, false, &start, &end)

	if got := BannerContentHash("<p>hi</p>", true, false, &start, &end); got != base {
		t.Fatal("the same content hashes differently")
	}
	// A time read back from Postgres has microseconds at most, and a zone of its own.
	later := start.Add(400 * time.Nanosecond).In(time.FixedZone("x", 3600*5))
	if got := BannerContentHash("<p>hi</p>", true, false, &later, &end); got != base {
		t.Fatal("sub-microsecond noise or the zone changed the hash")
	}

	changed := map[string]string{
		"html":      BannerContentHash("<p>hi!</p>", true, false, &start, &end),
		"customer":  BannerContentHash("<p>hi</p>", false, false, &start, &end),
		"csm":       BannerContentHash("<p>hi</p>", true, true, &start, &end),
		"no start":  BannerContentHash("<p>hi</p>", true, false, nil, &end),
		"no end":    BannerContentHash("<p>hi</p>", true, false, &start, nil),
		"end moved": BannerContentHash("<p>hi</p>", true, false, &start, &start),
	}
	for name, h := range changed {
		if h == base {
			t.Errorf("a different %s hashed the same", name)
		}
	}
	// Moving a value between fields must not collide: html "ab" + flags vs html "a" ...
	if BannerContentHash("a", true, false, nil, nil) == BannerContentHash("atrue", false, false, nil, nil) {
		t.Error("fields run together")
	}
}

func TestApprovalRequestJSONShape(t *testing.T) {
	hash := "secret-fingerprint"
	raw, err := json.Marshal(ApprovalRequest{ID: "i", EntityType: "banner", Status: "pending", ContentHash: &hash})
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if strings.Contains(body, hash) || strings.Contains(strings.ToLower(body), "hash") {
		t.Fatalf("the content hash is on the wire: %s", body)
	}
	for _, key := range []string{`"summary":null`, `"approvedBy":null`, `"rejectedBy":null`, `"decisionNote":null`, `"cancelledOn":null`, `"stale":false`} {
		if !strings.Contains(body, key) {
			t.Errorf("missing %s in %s", key, body)
		}
	}
}
