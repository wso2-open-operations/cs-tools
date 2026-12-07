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
	"testing"
)

func TestSystemUserReference(t *testing.T) {
	ref := SystemUserReference()
	if ref.Email != SystemAuthorLabel || ref.Name != "System" || ref.ID != nil || ref.IsInternal {
		t.Fatalf("unexpected system reference: %+v", ref)
	}
	b, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"id":null,"email":"system","name":"System"}`; got != want {
		t.Fatalf("wire shape = %s, want %s", got, want)
	}
}

func TestNewAuthorReference(t *testing.T) {
	if got := NewAuthorReference("", " System ", ""); got == nil || got.Email != SystemAuthorLabel || got.Name != "System" {
		t.Fatalf("the stored system sentinel must read back as the system user, got %+v", got)
	}
	got := NewAuthorReference("", "person@example.com", "A Person")
	if got == nil || got.Email != "person@example.com" || got.Name != "A Person" {
		t.Fatalf("anyone else must read back as themselves, got %+v", got)
	}
	if NewAuthorReference("", "", "") != nil {
		t.Fatal("no author at all must stay nil")
	}
}
