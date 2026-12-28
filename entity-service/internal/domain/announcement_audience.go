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

import (
	"encoding/json"
	"fmt"
	"strings"
)

// subscriptionTypeLabels names the subscription types an announcement's
// "all customer projects" audience can leave out, as the portal's checkboxes
// word them.
var subscriptionTypeLabels = map[string]string{
	"cloud_support":              "Cloud Support projects",
	"cloud_evaluation_support":   "Cloud Evaluation Support projects",
	"managed_cloud_subscription": "Managed Cloud Subscription projects",
	"internal_app_support":       "Internal App Support projects",
}

// DescribeAnnouncementAudience words the audience an announcement is sent to, in
// plain text, for the approver (the approval page and the approval email):
// which criteria were chosen and how many projects they resolve to. kind is
// "customer" or "eol"; productLabel is the product and version name of an EOL
// audience, looked up by the caller. projectCount is negative when unknown.
func DescribeAnnouncementAudience(kind string, definition json.RawMessage, projectCount int, productLabel string) string {
	var def struct {
		Scope                    string   `json:"scope"`
		ProjectIDs               []string `json:"projectIds"`
		ExcludeClosureStates     []string `json:"excludeClosureStates"`
		ExcludeSubscriptionTypes []string `json:"excludeSubscriptionTypes"`
	}
	_ = json.Unmarshal(definition, &def)

	var text string
	switch {
	case kind == "eol":
		if productLabel != "" {
			text = "Customers using " + productLabel
		} else {
			text = "Customers using the selected product version"
		}
	case def.Scope == "specific":
		text = fmt.Sprintf("Specific projects (%d selected)", len(def.ProjectIDs))
		return text
	default:
		text = "All customer projects"
		var skipped []string
		seen := map[string]bool{}
		types := normalizedTypes(def.ExcludeSubscriptionTypes)
		// The two cloud types read as one label only when both are left out, as
		// the portal's checkbox sets them; each reads on its own otherwise, so
		// the text never claims more than the audience excludes.
		if types["cloud_support"] && types["cloud_evaluation_support"] {
			skipped = append(skipped, "Cloud Support / Cloud Evaluation Support projects")
			seen["Cloud Support projects"], seen["Cloud Evaluation Support projects"] = true, true
		}
		for _, t := range def.ExcludeSubscriptionTypes {
			label, ok := subscriptionTypeLabels[strings.ToLower(strings.TrimSpace(t))]
			if !ok {
				label = strings.TrimSpace(t) + " projects"
			}
			if !seen[label] {
				seen[label] = true
				skipped = append(skipped, label)
			}
		}
		if len(def.ExcludeClosureStates) > 0 {
			skipped = append(skipped, strings.Join(def.ExcludeClosureStates, " / ")+" projects")
		}
		if len(skipped) > 0 {
			text += ", excluding " + strings.Join(skipped, ", ")
		}
	}
	if projectCount >= 0 {
		noun := "projects"
		if projectCount == 1 {
			noun = "project"
		}
		text += fmt.Sprintf(" (%d %s)", projectCount, noun)
	}
	return text
}

// normalizedTypes is the set of subscription types, lower-cased and trimmed.
func normalizedTypes(types []string) map[string]bool {
	out := make(map[string]bool, len(types))
	for _, t := range types {
		out[strings.ToLower(strings.TrimSpace(t))] = true
	}
	return out
}
