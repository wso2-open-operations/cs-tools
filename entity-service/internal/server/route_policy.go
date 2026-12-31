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

package server

// RoutePolicy states who may call a route. Every route this package registers
// declares one in routePolicyTables; TestRoutePolicyRegistry fails when a
// route has no declaration or when the declaration disagrees with the guard
// the router wraps the handler in. See ROUTE_POLICY.md.
//
// The registry is a declaration that a test checks. Nothing reads it while
// serving a request, so adding or changing an entry does not change what the
// service does.
type RoutePolicy int

const (
	// PolicyService: a service credential only. The router wraps the handler
	// in serviceOnly.
	PolicyService RoutePolicy = iota + 1
	// PolicyInternal: internal staff, or a service credential. The router
	// wraps the handler in internalOnly.
	PolicyInternal
	// PolicyProjectMember: a member of the project named in the path, or an
	// unrestricted caller. The router wraps the handler in projectMemberOnly.
	PolicyProjectMember
	// PolicyScoped: any authenticated caller. No router guard and no named
	// caller check: the handler reaches the database through repositories
	// built on repository.Scoped, so each statement runs with the caller's
	// identity and the tables' row-level security decides which rows the
	// caller reads or writes. The entry's note names the repositories, and
	// any step that runs under the system identity instead.
	PolicyScoped
	// PolicyServiceChecked: no router guard; the service layer (for a few
	// routes, the handler) checks the caller before doing any work. The
	// entry's note names the check.
	PolicyServiceChecked
	// PolicyPublic: deliberately open to a caller without a platform token,
	// such as a health probe or a signed webhook. The entry's note says what,
	// if anything, authenticates the request.
	PolicyPublic
	// PolicyUnclassified: a legacy route whose policy nobody has written down
	// yet. It says nothing about what the route does today. The number of
	// these may only go down (see maxUnclassifiedRoutes in the test).
	PolicyUnclassified
)

// String returns the policy's name as written in the tables.
func (p RoutePolicy) String() string {
	switch p {
	case PolicyService:
		return "PolicyService"
	case PolicyInternal:
		return "PolicyInternal"
	case PolicyProjectMember:
		return "PolicyProjectMember"
	case PolicyScoped:
		return "PolicyScoped"
	case PolicyServiceChecked:
		return "PolicyServiceChecked"
	case PolicyPublic:
		return "PolicyPublic"
	case PolicyUnclassified:
		return "PolicyUnclassified"
	default:
		return "invalid RoutePolicy"
	}
}

// routePolicyEntry is one route's declaration. Note is optional for the
// policies a router guard enforces, and required for PolicyServiceChecked
// (name the check) and PolicyPublic (say what authenticates the request).
type routePolicyEntry struct {
	Policy RoutePolicy
	Note   string
}

// routePolicyTable maps a route's exact pattern, as passed to the mux
// ("POST /outages/search"), to its declaration.
type routePolicyTable map[string]routePolicyEntry

// routePolicyTables lists the per-family tables (route_policy_*.go). A pattern
// is declared in exactly one of them; the test fails on a duplicate.
var routePolicyTables = []routePolicyTable{
	routePoliciesCases,
	routePoliciesOperations,
	routePoliciesPlatform,
	routePoliciesPlg,
	routePoliciesProducts,
	routePoliciesProjects,
	routePoliciesTeamSchedule,
}
