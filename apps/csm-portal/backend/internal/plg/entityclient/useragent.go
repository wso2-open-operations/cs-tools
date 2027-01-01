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

package entityclient

import "context"

// userAgentHeader carries the end user's sanitized User-Agent to entity-service,
// whose own request would otherwise show only this backend's HTTP client.
const userAgentHeader = "X-CSM-User-Agent"

// The BFF's middleware stores the sanitized User-Agent under its own unexported
// key, so this package cannot read it. WithUserAgent is called by the PLG
// middleware to put a copy where the client can find it, for the same reason
// WithCorrelationID is: a value in the request context under another package's
// key never reaches the wire.
type userAgentKey struct{}

// WithUserAgent returns a context carrying the User-Agent for outgoing requests.
func WithUserAgent(ctx context.Context, ua string) context.Context {
	return context.WithValue(ctx, userAgentKey{}, ua)
}

func userAgentFromContext(ctx context.Context) string {
	v, _ := ctx.Value(userAgentKey{}).(string)
	return v
}
