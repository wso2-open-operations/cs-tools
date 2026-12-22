// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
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

package alertsource

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
)

// TestSamples_AnAlertWithNoServiceGetsNoServiceOrTheCatchAll pins what each source gives an alert that names no
// service: nothing, or a value model.IsCatchAllService knows. The smart incident creator leaves both out of grouping,
// so a new source or a changed default that fills in another name would put unrelated alerts into one window.
func TestSamples_AnAlertWithNoServiceGetsNoServiceOrTheCatchAll(t *testing.T) {
	t.Setenv("SITE24X7_ALERT_CONFIG", `{"TagList":{"Service":"Service","Category":"Category","Environment":"Environment"}}`)
	r, err := New()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(samplesDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		source := strings.TrimSuffix(base, resolvedSuffix)
		t.Run(base, func(t *testing.T) {
			transform, ok := r.Lookup(source)
			if !ok {
				t.Fatalf("no source %q", source)
			}
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			// Each sample names its service as the token; blank it, as a source that sends none would.
			alerts, err := transform(bytes.ReplaceAll(raw, []byte(sampleToken), nil))
			if err != nil {
				t.Fatalf("%s with no service: %v", base, err)
			}
			for _, a := range alerts {
				if a.Service != "" && !model.IsCatchAllService(a.Service) {
					t.Errorf("%s with no service gives service %q: add it to model.IsCatchAllService or leave it empty", base, a.Service)
				}
			}
		})
	}
}
