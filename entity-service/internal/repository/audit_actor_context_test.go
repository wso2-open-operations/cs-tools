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

package repository

import (
	"context"
	"testing"
)

func TestAuditActorFromContext(t *testing.T) {
	scoped := WithCallerIdentity(context.Background(), SearchScope{AuditActor: "scope@example.com", ViewerEmail: "viewer@example.com"})
	cases := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"nothing set", context.Background(), ""},
		{"the explicit actor, trimmed", WithAuditActor(context.Background(), "  jane@example.com "), "jane@example.com"},
		{"the caller identity's audit actor", scoped, "scope@example.com"},
		{"the caller identity's viewer when it names no audit actor", WithCallerIdentity(context.Background(), SearchScope{ViewerEmail: "viewer@example.com"}), "viewer@example.com"},
		{"the explicit actor wins over the caller identity", WithAuditActor(scoped, "jane@example.com"), "jane@example.com"},
		{"a blank explicit actor falls back to the caller identity", WithAuditActor(scoped, "  "), "scope@example.com"},
	}
	for _, c := range cases {
		if got := AuditActorFromContext(c.ctx); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
