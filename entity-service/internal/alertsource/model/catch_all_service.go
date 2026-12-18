// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package model

import (
	"slices"
	"strings"
)

// catchAllServices are the services the source transforms fill in for an alert that names none (their
// defaults["SERVICE"]), normalised as IsCatchAllService compares them. Every source's sample pins this set
// (TestSamples_AnAlertWithNoServiceGetsNoServiceOrTheCatchAll).
var catchAllServices = map[string]bool{
	"managed services": true, // managed_services (OpenSearch, Datadog, Elasticsearch, OpenObserve, Icinga), Managed Services (Prometheus, GCP)
}

// CatchAllServices returns the catch-all names in IsCatchAllService's normalised form (lower case, words joined by
// one space), sorted, for a query that compares names normalised the same way.
func CatchAllServices() []string {
	out := make([]string, 0, len(catchAllServices))
	for n := range catchAllServices {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// IsCatchAllService says whether service is a fill-in a source gave an alert that named no service of its own:
// it ignores case, surrounding space, and whether words are joined by spaces, underscores or hyphens. Alerts of
// unrelated systems share it, so it names no deployment.
func IsCatchAllService(service string) bool {
	words := strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(service)))
	return catchAllServices[strings.Join(words, " ")]
}
