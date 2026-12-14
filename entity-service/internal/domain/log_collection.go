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

package domain

// StartLogCollectionRequest is a Component Log Request's form answers, the
// body of POST /cases/{id}/log-collection. The requester is not part of it:
// it is the signed-in user the call is made for. At least one of PodName,
// ComponentID or Namespace says whose logs to collect.
type StartLogCollectionRequest struct {
	Cluster     string `json:"cluster"`
	Environment string `json:"environment,omitempty"`
	PodName     string `json:"podName,omitempty"`
	StartTime   string `json:"startTime"`
	EndTime     string `json:"endTime"`
	// NamedEmails is the comma-separated list of people given access to the logs.
	NamedEmails string `json:"namedEmails"`
	Namespace   string `json:"namespace,omitempty"`
	Component   string `json:"component,omitempty"`
	// ComponentID and EnvironmentID are Choreo's UUIDs, as on a CRE case.
	ComponentID   string `json:"componentId,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Query         string `json:"query,omitempty"`
}
