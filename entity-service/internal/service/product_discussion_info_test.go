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

package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

func TestParseProductDiscussionInfo(t *testing.T) {
	footer := "Product : is-6.1.0\nUpdate level : U7\nWSO2 case id : ACME-1\nCase number : CS1\nPublic Git Issue : https://github.com/o/r/issues/9\nABT Team : Sirius\nOpened by : a@wso2.com"
	full := &domain.ProductDiscussionInfo{
		Product: strp("is-6.1.0"), UpdateLevel: strp("U7"), WSO2CaseID: strp("ACME-1"), CaseNumber: strp("CS1"),
		PublicGitIssue: strp("https://github.com/o/r/issues/9"), ABTTeam: strp("Sirius"), OpenedBy: strp("a@wso2.com"),
	}
	allUndefined := "Product : undefined\nUpdate level : undefined\nWSO2 case id : undefined\nCase number : undefined\nPublic Git Issue : undefined\nABT Team : undefined\nOpened by : undefined"
	tests := []struct {
		name, body string
		want       *domain.ProductDiscussionInfo
	}{
		{"portal-created body", "The server hangs.\n\nHotfix Required : Yes\n\n" + footer, full},
		{"quoted footer in the description, real footer last",
			"Quoting an older issue:\n\nProduct : old-1.0\nABT Team : Old\nOpened by : old@wso2.com\n\n" + footer, full},
		{"no footer", "Just a description : with a colon.\nProduct: not a footer line\nHotfix Required : Yes", nil},
		{"empty body", "", nil},
		{"all undefined is an object with nil fields", allUndefined, &domain.ProductDiscussionInfo{}},
		{"a last undefined wins over an earlier value", "Opened by : first@wso2.com\nOpened by : undefined", &domain.ProductDiscussionInfo{}},
		{"empty value is nil", "ABT Team :\nOpened by : a@wso2.com", &domain.ProductDiscussionInfo{OpenedBy: strp("a@wso2.com")}},
		{"CRLF body", "text\r\n\r\n" + "Product : is\r\nOpened by : a@wso2.com\r\n", &domain.ProductDiscussionInfo{Product: strp("is"), OpenedBy: strp("a@wso2.com")}},
		{"labels are case-sensitive", "product : x\nUPDATE LEVEL : y\nOpened By : z", nil},
		{"whitespace around the label and value", "  ABT Team  :   Sirius  ", &domain.ProductDiscussionInfo{ABTTeam: strp("Sirius")}},
		{"value with a colon", "Public Git Issue : https://x.test/a : b", &domain.ProductDiscussionInfo{PublicGitIssue: strp("https://x.test/a : b")}},
		{"hotfix line is ignored", "Hotfix Required : Yes", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseProductDiscussionInfo(tc.body); !reflect.DeepEqual(got, tc.want) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(tc.want)
				t.Errorf("got %s, want %s", g, w)
			}
		})
	}
}

// The info the portal parses is what buildProductDiscussionBody wrote.
func TestParseProductDiscussionInfo_RoundTripsTheBuiltBody(t *testing.T) {
	body := buildProductDiscussionBody(domain.CreateProductWorkItemRequest{Description: "Details.", UpdateLevel: "U9"}, "product/is",
		productDiscussionFooterContext{Number: "CS7", InternalID: "ACME-7", Team: "Sirius", OpenedBy: "a@wso2.com"})
	got := ParseProductDiscussionInfo(body)
	want := &domain.ProductDiscussionInfo{Product: strp("product/is"), UpdateLevel: strp("U9"), WSO2CaseID: strp("ACME-7"),
		CaseNumber: strp("CS7"), ABTTeam: strp("Sirius"), OpenedBy: strp("a@wso2.com")}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		t.Errorf("got %s", g)
	}
}
