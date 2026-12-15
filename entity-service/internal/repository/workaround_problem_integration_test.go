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

// LinkWorkaroundProblem completes a problem CreateProblemFromServiceNow just
// inserted -- its group -- and links the incident to it, leaving every value
// ServiceNow gave it alone. Run with ENTITY_TEST_DATABASE_URL; seeded rows
// are deleted after.
const (
	wpGroupID    = "47777777-0000-0000-0000-0000000000f1"
	wpServiceID  = "47777777-0000-0000-0000-0000000000f2"
	wpIncidentID = "47777777-0000-0000-0000-0000000000f3"
	wpProblemID  = "47777777-0000-0000-0000-0000000000f4"
)

