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

package statuspage

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPostSnapshot_SendsTheSnapshotEvent(t *testing.T) {
	var path, sig string
	var body map[string]json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		path, sig = r.URL.Path, r.Header.Get("X-Webhook-Signature")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
	}))
	defer srv.Close()
	w, err := New(map[string]string{"choreo": srv.URL + "/hooks/csm"}, map[string]string{"default": "Secret tok"})
	if err != nil {
		t.Fatal(err)
	}
	err = w.PostSnapshot(context.Background(), Snapshot{
		Cloud: "choreo", GeneratedAt: "2026-12-23T10:00:00.000Z", Heartbeat: true,
		Monitors: json.RawMessage(`{"cp":[]}`), Incidents: json.RawMessage(`{}`), Availabilities: json.RawMessage(`{"cp":[]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/hooks/csm/api/v1/webhook" || sig != "Secret tok" {
		t.Errorf("path=%q sig=%q", path, sig)
	}
	for k, want := range map[string]string{
		"event": `"snapshot"`, "cloud": `"choreo"`, "timestamp": `"2026-12-23T10:00:00.000Z"`,
		"sequence": `"2026-12-23T10:00:00.000Z"`, "heartbeat": `true`,
		"data": `{"monitors":{"cp":[]},"incidents":{},"availabilities":{"cp":[]}}`,
	} {
		if string(body[k]) != want {
			t.Errorf("body[%s] = %s, want %s", k, body[k], want)
		}
	}
}

func TestPostSnapshot_UnknownCloudAndBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer srv.Close()
	w, _ := New(map[string]string{"choreo": srv.URL}, map[string]string{"default": "Secret tok"})
	if err := w.PostSnapshot(context.Background(), Snapshot{Cloud: "nope"}); err == nil {
		t.Error("unknown cloud must fail")
	}
	if err := w.PostSnapshot(context.Background(), Snapshot{Cloud: "choreo", GeneratedAt: "2026-12-23T10:00:00.000Z", Monitors: json.RawMessage(`{}`), Incidents: json.RawMessage(`{}`), Availabilities: json.RawMessage(`{}`)}); err == nil {
		t.Error("a 400 from the page must fail")
	}
}
