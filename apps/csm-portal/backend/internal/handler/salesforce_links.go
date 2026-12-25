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
	"net/url"
	"strings"
)

// salesforceLinks builds the deep links the webapp renders on an account's, a
// project's and a user's (a contact's) Salesforce id. The zero value (empty
// base) is "feature off": every method leaves a response untouched.
type salesforceLinks struct {
	base string // absolute https URL, no trailing slash; "" = off
}

const (
	salesforceAccountObject = "Account"
	salesforceProjectObject = "Project__c"
	salesforceContactObject = "Contact"
	salesforceURLField      = "salesforceUrl"
)

// newSalesforceLinks normalizes base (trims whitespace and trailing slashes).
// Validation of the URL itself happens at startup (loadSalesforceBaseURL).
func newSalesforceLinks(base string) salesforceLinks {
	return salesforceLinks{base: strings.TrimRight(strings.TrimSpace(base), "/")}
}

// recordURL returns the Lightning record page for the object and id, or ""
// when the feature is off or the id is blank. The id is path-escaped.
func (l salesforceLinks) recordURL(object, id string) string {
	id = strings.TrimSpace(id)
	if l.base == "" || id == "" {
		return ""
	}
	return l.base + "/lightning/r/" + object + "/" + url.PathEscape(id) + "/view"
}

// annotateObject adds salesforceUrl to a JSON object response built from its
// sfId. Any other body (not an object, or no usable sfId) is returned as is,
// as is the body when the feature is off. Other members keep their raw bytes.
func (l salesforceLinks) annotateObject(body []byte, object string) []byte {
	if l.base == "" {
		return body
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return body
	}
	if !l.annotateMap(m, object) {
		return body
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// annotateList adds salesforceUrl to every object under the top-level array
// member key (for example "accounts" in a search response).
func (l salesforceLinks) annotateList(body []byte, key, object string) []byte {
	if l.base == "" {
		return body
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return body
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(m[key], &rows); err != nil {
		return body
	}
	changed := false
	for i, raw := range rows {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil || row == nil {
			continue
		}
		if !l.annotateMap(row, object) {
			continue
		}
		if b, err := json.Marshal(row); err == nil {
			rows[i] = b
			changed = true
		}
	}
	if !changed {
		return body
	}
	rowsJSON, err := json.Marshal(rows)
	if err != nil {
		return body
	}
	m[key] = rowsJSON
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// annotateMap sets salesforceUrl on m from its sfId and reports whether m
// changed. A salesforceUrl already present is dropped first (the upstream never
// sends one, and a stale value must not survive without an sfId).
func (l salesforceLinks) annotateMap(m map[string]json.RawMessage, object string) bool {
	_, had := m[salesforceURLField]
	delete(m, salesforceURLField)
	var sfID string
	if err := json.Unmarshal(m["sfId"], &sfID); err != nil {
		return had
	}
	link := l.recordURL(object, sfID)
	if link == "" {
		return had
	}
	b, err := json.Marshal(link)
	if err != nil {
		return had
	}
	m[salesforceURLField] = b
	return true
}
