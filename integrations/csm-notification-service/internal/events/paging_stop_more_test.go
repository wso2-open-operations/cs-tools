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

package events

import (
	"strings"
	"testing"
)

const stopPayload = `{"targetType":"case","targetId":"c-1","reason":"opened by mistake",` +
	`"requestedBy":"Jane Lead","requestedAt":"2026-12-08T10:00:00Z"}`

// Scenario: a stop with no requestedAt is refused, empty or missing, because
// a mail-alert stop needs the time to know which ladders it ends.
func TestValidate_PagingStopRequested_EmptyRequestedAtIsRefused(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":   strings.Replace(stopPayload, "2026-12-08T10:00:00Z", "", 1),
		"missing": strings.Replace(stopPayload, `,"requestedAt":"2026-12-08T10:00:00Z"`, "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if err := Validate("c-1", TypePagingStopRequested, []byte(raw)); err == nil {
				t.Fatal("accepted; want an error")
			}
		})
	}
}

// Scenario: pin what is checked today. Only an empty reason or targetId is
// refused here; a whitespace-only one passes this layer. The reason's real
// floor lives in entity-service, which refuses a reason under 3 characters
// before it publishes the event, so this service does not repeat that check.
func TestValidate_PagingStopRequested_WhitespaceOnlyFieldsPassTodayPinned(t *testing.T) {
	t.Run("whitespace-only reason", func(t *testing.T) {
		raw := strings.Replace(stopPayload, `"opened by mistake"`, `"   "`, 1)
		if err := Validate("c-1", TypePagingStopRequested, []byte(raw)); err != nil {
			t.Fatalf("whitespace-only reason refused (%v); this pins today's behaviour, update it if the check moves here", err)
		}
	})
	t.Run("whitespace-only targetId", func(t *testing.T) {
		raw := strings.Replace(stopPayload, `"c-1"`, `"  "`, 1)
		if err := Validate("  ", TypePagingStopRequested, []byte(raw)); err != nil {
			t.Fatalf("whitespace-only targetId refused (%v); this pins today's behaviour", err)
		}
		// The entity id must still equal the target id exactly.
		if err := Validate("", TypePagingStopRequested, []byte(raw)); err == nil {
			t.Fatal("an entityId that differs from the targetId was accepted")
		}
	})
}
