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

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The creation request's error note is cut to 500 characters, never inside a
// multibyte character (RecordOutcome, AbandonCreation).
func TestTruncateColumn_Multibyte(t *testing.T) {
	note := strings.Repeat("é", 499) + "日本語"
	got := truncateColumn(note, 500)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 500 || !strings.HasSuffix(got, "é日") {
		t.Fatalf("truncateColumn = %q (%d runes, valid=%v)", got, utf8.RuneCountInString(got), utf8.ValidString(got))
	}
	if short := "ünïcode"; truncateColumn(short, 500) != short {
		t.Errorf("a short note was changed")
	}
}
