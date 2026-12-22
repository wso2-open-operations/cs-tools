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
	"strings"
)

type auditActorContextKey struct{}

// WithAuditActor names the person a write is made for, for the field-level audit log (app.audit_actor). It is read
// by repositories that write through a plain pool rather than Scoped (AuditActorFromContext). Unlike WithCallerIdentity it
// changes nothing about what a caller may see, so it is safe on a context other repositories read too.
func WithAuditActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, auditActorContextKey{}, strings.TrimSpace(actor))
}

// AuditActorFromContext is the person to name in the audit log: the WithAuditActor value, else the caller identity's own
// audit actor, else "" (the audit trigger then falls back to the database role).
func AuditActorFromContext(ctx context.Context) string {
	if v, _ := ctx.Value(auditActorContextKey{}).(string); v != "" {
		return v
	}
	if scope, ok := CallerIdentityFromContext(ctx); ok {
		return scope.auditActor()
	}
	return ""
}
