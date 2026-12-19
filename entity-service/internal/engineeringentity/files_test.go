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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package engineeringentity

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

func TestFileContent_DecodesWrappedBase64(t *testing.T) {
	want := strings.Repeat("account: example-account\n", 10)
	enc := base64.StdEncoding.EncodeToString([]byte(want))
	var wrapped strings.Builder
	for i := 0; i < len(enc); i += 60 {
		wrapped.WriteString(enc[i:min(i+60, len(enc))] + "\n")
	}
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		writeJSON(w, 200, map[string]any{"content": wrapped.String(), "url": "https://example.com/f", "sha": "abc"})
	})
	got, err := o.client().FileContent(t.Context(), "example-org", "example-repo", ".github/example-config.yml")
	if err != nil || string(got) != want {
		t.Fatalf("got %q err %v", got, err)
	}
	c := o.calls[0]
	if c.Method != "GET" || c.URI != "/engineering/orgs/example-org/repos/example-org/example-repo/contents/.github%2Fexample-config.yml" {
		t.Fatalf("request = %+v", c)
	}
}

func TestFileContent_NotFoundIsNilNil(t *testing.T) {
	o := newOpsServer(t, func(_ recorded, w http.ResponseWriter) {
		writeJSON(w, 404, map[string]any{"message": "File not found"})
	})
	got, err := o.client().FileContent(t.Context(), "example-org", "example-repo", "x.yml")
	if got != nil || err != nil {
		t.Fatalf("got %v err %v, want nil nil", got, err)
	}
}

func TestFileContent_BadContentAndOversize(t *testing.T) {
	o := newOpsServer(t, func(r recorded, w http.ResponseWriter) {
		if strings.HasSuffix(r.URI, "big.yml") {
			writeJSON(w, 200, map[string]any{"content": base64.StdEncoding.EncodeToString(make([]byte, maxFileBytes+1))})
			return
		}
		writeJSON(w, 200, map[string]any{"content": "***not base64***"})
	})
	if _, err := o.client().FileContent(t.Context(), "o", "r", "bad.yml"); err == nil {
		t.Fatal("invalid base64 must be an error")
	}
	if _, err := o.client().FileContent(t.Context(), "o", "r", "big.yml"); err == nil {
		t.Fatal("oversize file must be an error")
	}
}
