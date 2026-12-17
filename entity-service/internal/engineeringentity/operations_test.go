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

package engineeringentity

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

func TestOperations_NonSuccessIsGithubErrorWithoutBodyOrSecret(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		writeJSON(w, 500, map[string]any{"message": "upstream said " + testSecret + " and a@example.com"})
	})
	c := o.client()
	ctx := t.Context()
	calls := map[string]func() error{
		"CreateComment": func() error { _, err := c.CreateComment(ctx, testIssue, "x"); return err },
		"ListComments":  func() error { _, err := c.ListComments(ctx, testIssue); return err },
		"SetLabels":     func() error { return c.SetLabels(ctx, testIssue, []string{"a"}) },
		"AddLabel":      func() error { return c.AddLabel(ctx, testIssue, "a") },
		"RemoveLabel":   func() error { return c.RemoveLabel(ctx, testIssue, "a") },
		"SetState":      func() error { return c.SetState(ctx, testIssue, github.StateOpen) },
		"FileContent":   func() error { _, err := c.FileContent(ctx, "o", "r", "f.yml"); return err },
	}
	for name, run := range calls {
		err := run()
		var apiErr *github.Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != 500 {
			t.Fatalf("%s: err = %v, want *github.Error 500", name, err)
		}
		if strings.Contains(err.Error(), testSecret) || strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "upstream said") {
			t.Fatalf("%s: error leaks the response: %v", name, err)
		}
	}
}

func TestOperations_ShareOneCachedToken(t *testing.T) {
	o := labelServer(t, "bug")
	c := o.client()
	_ = c.AddLabel(t.Context(), testIssue, "x")
	_, _ = c.ListComments(t.Context(), testIssue)
	_ = c.SetState(t.Context(), testIssue, github.StateOpen)
	if o.tokens != 1 {
		t.Fatalf("token requests = %d, want 1", o.tokens)
	}
	for _, call := range o.calls {
		if call.Auth != "Bearer token-1" {
			t.Fatalf("auth = %q", call.Auth)
		}
	}
}

func TestOperations_RefreshTokenOn401(t *testing.T) {
	first := true
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		if first {
			first = false
			w.WriteHeader(401)
			return
		}
		writeJSON(w, 200, map[string]any{})
	})
	if err := o.client().SetState(t.Context(), testIssue, github.StateClosed); err != nil {
		t.Fatal(err)
	}
	if o.tokens != 2 || o.calls[1].Auth != "Bearer token-2" {
		t.Fatalf("tokens=%d calls=%+v", o.tokens, o.calls)
	}
}

func TestOperations_IncompleteReferencesRefused(t *testing.T) {
	c := New("https://example.com", ClientCredentialsConfig{})
	if err := c.SetState(t.Context(), github.Issue{Owner: "o"}, github.StateOpen); err == nil {
		t.Fatal("incomplete issue must be refused")
	}
	if _, err := c.FileContent(t.Context(), "", "r", "f"); err == nil {
		t.Fatal("incomplete file reference must be refused")
	}
}
