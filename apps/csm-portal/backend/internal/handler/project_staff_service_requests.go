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

import (
	"encoding/json"
	"slices"
	"strings"
)

// staffServiceRequestTypes are the project types on which CSM staff may raise
// service requests on a CDP customer's behalf, such as a Component Log Request.
// A project type's own rules, which the customer portal keeps, allow none on a
// CDP product (category "cl"), and none at all on a Subscription project.
var staffServiceRequestTypes = map[string]bool{
	"cloud_support":              true,
	"cloud_evaluation_support":   true,
	"managed_cloud_subscription": true,
	"subscription":               true,
}

const cdpProductCategory = "cl"

// asSubscriptionType turns a project type name ("Cloud Support") into the
// subscriptionType the entity service reports for it ("cloud_support").
func asSubscriptionType(projectTypeName string) string {
	return strings.ToLower(strings.ReplaceAll(projectTypeName, " ", "_"))
}

// withStaffServiceRequestsOnProject marks a project of a staffServiceRequestTypes
// type as able to have service requests (hasSr). Any other project, or a body
// that is not a project, is returned unchanged.
func withStaffServiceRequestsOnProject(project []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(project, &fields) != nil {
		return project
	}
	var subscriptionType string
	if json.Unmarshal(fields["subscriptionType"], &subscriptionType) != nil || !staffServiceRequestTypes[subscriptionType] {
		return project
	}
	fields["hasSr"] = json.RawMessage("true")
	return marshalOr(fields, project)
}

// withStaffServiceRequestsOnMetadata gives a project of a staffServiceRequestTypes
// type service request access and, when its service requests are limited to
// some product categories, adds CDP's. Any other project's metadata, or a body
// that is not project metadata, is returned unchanged.
func withStaffServiceRequestsOnMetadata(metadata []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(metadata, &fields) != nil {
		return metadata
	}
	var features map[string]json.RawMessage
	if json.Unmarshal(fields["features"], &features) != nil {
		return metadata
	}
	var projectType struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(features["projectType"], &projectType) != nil || !staffServiceRequestTypes[asSubscriptionType(projectType.Name)] {
		return metadata
	}
	features["hasServiceRequestReadAccess"] = json.RawMessage("true")
	features["hasServiceRequestWriteAccess"] = json.RawMessage("true")
	// An empty list means no limit, so only a non-empty one needs CDP added.
	var categories []string
	if json.Unmarshal(features["srProductCategories"], &categories) == nil &&
		len(categories) > 0 && !slices.Contains(categories, cdpProductCategory) {
		withCDP, err := json.Marshal(append(categories, cdpProductCategory))
		if err != nil {
			return metadata
		}
		features["srProductCategories"] = withCDP
	}
	encodedFeatures, err := json.Marshal(features)
	if err != nil {
		return metadata
	}
	fields["features"] = encodedFeatures
	return marshalOr(fields, metadata)
}

func marshalOr(fields map[string]json.RawMessage, original []byte) []byte {
	encoded, err := json.Marshal(fields)
	if err != nil {
		return original
	}
	return encoded
}
