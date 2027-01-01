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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestProductDiscussionSyncRoutesAreGatedAndServiceOnly pins two things about the
// reconciliation and backfill routes: they sit inside the git internals block
// (registered only when the flag is on, with an engineering entity URL and a
// database), and each is wrapped in serviceOnly (a user token, internal or not,
// gets 403: every call writes to many work items).
func TestProductDiscussionSyncRoutesAreGatedAndServiceOnly(t *testing.T) {
	// The block is the body of registerProductWorkItemRoutes; the "exactly once"
	// counts below look at every route file.
	family, err := os.ReadFile("routes_product_work_items.go")
	if err != nil {
		t.Fatalf("read routes_product_work_items.go: %v", err)
	}
	src := string(routeSources(t))
	gate := strings.Index(string(family), "if cfg.GitInternalsServed(db != nil)")
	if gate < 0 {
		t.Fatal("the git internals block was not found in routes_product_work_items.go")
	}
	block := string(family)[gate:]
	for _, route := range []string{"POST /product-work-items/reconcile", "POST /product-work-items/backfill"} {
		re := regexp.MustCompile(`mux\.HandleFunc\("` + regexp.QuoteMeta(route) + `",\s*serviceOnly\(`)
		if !re.MatchString(block) {
			t.Errorf("%s must be registered inside the git internals block and wrapped in serviceOnly", route)
		}
		if strings.Count(src, `"`+route+`"`) != 1 {
			t.Errorf("%s must be registered exactly once", route)
		}
	}
}

// TestProductDiscussionWriteRoutesAreGatedAndInternalOnly: the write-back routes sit in
// the same git internals block, each wrapped in internalOnly, and the worker that
// delivers them is started in cmd/api under the very same predicate
// (Config.GitInternalsServed), so with the flag off neither exists.
func TestProductDiscussionWriteRoutesAreGatedAndInternalOnly(t *testing.T) {
	// The block is the body of registerProductWorkItemRoutes; the "exactly once"
	// counts below look at every route file.
	family, err := os.ReadFile("routes_product_work_items.go")
	if err != nil {
		t.Fatalf("read routes_product_work_items.go: %v", err)
	}
	src := string(routeSources(t))
	gate := strings.Index(string(family), "if cfg.GitInternalsServed(db != nil)")
	if gate < 0 {
		t.Fatal("the git internals block was not found in routes_product_work_items.go")
	}
	block := string(family)[gate:]
	for _, route := range []string{
		"POST /product-work-items/{id}/comments", "POST /product-work-items/{id}/board-status",
		"POST /product-work-items/{id}/close", "POST /product-work-items/{id}/commands/{commandId}/retry",
	} {
		re := regexp.MustCompile(`mux\.HandleFunc\("` + regexp.QuoteMeta(route) + `",\s*internalOnly\(`)
		if !re.MatchString(block) {
			t.Errorf("%s must be registered inside the git internals block and wrapped in internalOnly", route)
		}
		if strings.Count(src, `"`+route+`"`) != 1 {
			t.Errorf("%s must be registered exactly once", route)
		}
	}
	mb, err := os.ReadFile("../../cmd/api/main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	main := string(mb)
	at := strings.Index(main, "if cfg.GitInternalsServed(pool != nil) {")
	if at < 0 || !strings.Contains(main[at:], "NewProductDiscussionCommandWorker") || strings.Count(main, "NewProductDiscussionCommandWorker") != 1 {
		t.Error("the write-back worker must be started once, under cfg.GitInternalsServed(pool != nil)")
	}
}
