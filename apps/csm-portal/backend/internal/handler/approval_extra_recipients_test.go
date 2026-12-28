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
	"reflect"
	"testing"
)

func TestCleanExtraRecipients(t *testing.T) {
	got, msg := cleanExtraRecipients([]string{"a@wso2.com", "A@WSO2.com", "b@choreolabs.com"})
	if msg != "" || !reflect.DeepEqual(got, []string{"a@wso2.com", "b@choreolabs.com"}) {
		t.Fatalf("got %v %q", got, msg)
	}
	for _, bad := range []string{"someone@gmail.com", "not-an-email", "Name <a@wso2.com>", "a@notwso2.com"} {
		if _, msg := cleanExtraRecipients([]string{bad}); msg == "" {
			t.Errorf("%q was accepted", bad)
		}
	}
	tooMany := make([]string, maxExtraRecipients+1)
	for i := range tooMany {
		tooMany[i] = "x@wso2.com"
	}
	if _, msg := cleanExtraRecipients(tooMany); msg == "" {
		t.Error("too many accepted")
	}
	if got, msg := cleanExtraRecipients(nil); msg != "" || got == nil {
		t.Errorf("nil gave %v %q, want an empty list", got, msg)
	}
}

func TestMergeRecipients(t *testing.T) {
	got := mergeRecipients([]string{"approver@wso2.com", "Me@wso2.com"}, []string{"approver@WSO2.com", "extra@wso2.com"}, "me@wso2.com")
	want := []string{"approver@wso2.com", "extra@wso2.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
