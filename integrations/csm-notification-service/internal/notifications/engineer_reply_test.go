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

package notifications

import (
	"strings"
	"testing"
)

func TestRenderEngineerCommentAddedEmail_LabelFollowsTheNameAndBoxHasAStripe(t *testing.T) {
	out, _ := RenderEngineerCommentAddedEmail("Jane Doe", "CS1", "Broke", "update", "https://x/c", "https://x/case", "")
	label := "(Choreo Labs Support)"
	name, at := strings.Index(out, "Jane Doe"), strings.Index(out, label)
	if at < 0 {
		t.Fatalf("no %q label in the engineer's email", label)
	}
	if name < 0 || name > at {
		t.Errorf("label must come after the name (name at %d, label at %d)", name, at)
	}
	if next := strings.Index(out[at:], "commented on case"); next < 0 || next > 120 {
		t.Error(`label should sit directly before "commented on case"`)
	}
	if !strings.Contains(out, "border-left:4px solid rgb(71,96,146)") {
		t.Error("the comment box has no stripe")
	}
	if strings.Contains(out, "[ENGINEER_STRIPE]") {
		t.Error("stripe placeholder left in the email")
	}
}

func TestRenderCommentAddedEmail_NoLabelOrStripeForAnyoneElse(t *testing.T) {
	out, _ := RenderCommentAddedEmail("Jane Doe", "CS1", "Broke", "update", "https://x/c", "https://x/case", "")
	if strings.Contains(out, "Support)") || strings.Contains(out, "border-left:4px") || strings.Contains(out, "[ENGINEER_STRIPE]") {
		t.Error("a comment that is not an engineer's must carry no label or stripe")
	}
	ann, _ := RenderAnnouncementCommentAddedEmail("CS1", "Broke", "update", "https://x/c", "https://x/case", "")
	if strings.Contains(ann, "Support)") || strings.Contains(ann, "border-left:4px") || strings.Contains(ann, "[ENGINEER_STRIPE]") {
		t.Error("an announcement's comment names nobody, so it has no label or stripe")
	}
}

func TestRenderEngineerCommentAddedEmail_StillEscapesTheName(t *testing.T) {
	out, _ := RenderEngineerCommentAddedEmail(`<b>x</b> "Jane"`, "CS1", "Broke", "update", "https://x/c", "https://x/case", "")
	if strings.Contains(out, "<b>x</b>") {
		t.Error("the name must be escaped before the label is added")
	}
}
