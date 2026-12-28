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

package handler

import "github.com/wso2-open-operations/cs-tools/operations/csm-integration-service/internal/middleware"

// jwtAssertionHeader is the header Choreo's API Manager gateway forwards
// naming which application it already authenticated. See
// CaseHandler.clientActorEmails' own doc comment for what this is used for.
const jwtAssertionHeader = middleware.JWTAssertionHeader

// clientIDFromJWTAssertion returns the calling application's client id from
// the gateway-forwarded assertion, or "" when absent or malformed; every
// caller treats "" as "skip the enrichment and forward the request unchanged".
// The decode (unvalidated, informational) lives in middleware so the access
// logger shares it; see middleware.ClientIDFromJWTAssertion.
func clientIDFromJWTAssertion(raw string) string {
	return middleware.ClientIDFromJWTAssertion(raw)
}
