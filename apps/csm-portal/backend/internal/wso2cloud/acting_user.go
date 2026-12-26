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

package wso2cloud

import (
	"context"
	"errors"
	"regexp"
)

// actingUserKey is the context key of the person a billing call is made for.
type actingUserKey struct{}

// actingUserRe is what WSO2 Cloud accepts in X-Acting-User: letters, digits,
// '.', '_' and '-', at most 128 characters. An email is refused with a 400.
var actingUserRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ErrNoActingUser is returned when a billing call has no valid acting user in
// its context: WSO2 Cloud records every call against the person who made it.
var ErrNoActingUser = errors.New("the billing call names no acting user")

// WithActingUser returns ctx carrying the identity provider user id of the
// person a billing call is made for (the approver, or the requester of a
// customer upgrade). Every billing call sends it as X-Acting-User.
func WithActingUser(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, actingUserKey{}, userID)
}

// ActingUser returns the acting user in ctx, or ErrNoActingUser when there is
// none or it is not an id WSO2 Cloud accepts.
func ActingUser(ctx context.Context) (string, error) {
	id, _ := ctx.Value(actingUserKey{}).(string)
	if !actingUserRe.MatchString(id) {
		return "", ErrNoActingUser
	}
	return id, nil
}
