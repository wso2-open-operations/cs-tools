// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package middleware

import "context"

// StatusClientClosedRequest is the status recorded when the client went away
// before the response was written. net/http has no constant for it.
const StatusClientClosedRequest = 499

type inboundContextKey struct{}

// withInboundContext remembers the request's own context, so a cancellation by
// the client can be told apart from one this service caused itself.
func withInboundContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, inboundContextKey{}, ctx)
}

// clientAborted reports whether ctx was cancelled because the client cancelled
// the request. It is false for a deadline, for a context this service cancelled
// while the client was still there, and for work detached from the request with
// context.WithoutCancel: a failure in any of those is still a server failure.
func clientAborted(ctx context.Context) bool {
	inbound, ok := ctx.Value(inboundContextKey{}).(context.Context)
	return ok && ctx.Err() == context.Canceled && inbound.Err() == context.Canceled
}
