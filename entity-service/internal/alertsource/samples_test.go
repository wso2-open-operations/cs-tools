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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
)

const (
	samplesDir     = "testdata/samples"
	resolvedSuffix = "-resolved"
	sampleToken    = "e2e-svc"
)

// TestSamples_EveryFileTransforms: each webhook sample in testdata/samples still goes through its source's transform the way the consumer runs it, and every registry source has a firing sample, so a new source cannot be added without one.
func TestSamples_EveryFileTransforms(t *testing.T) {
	// Site24x7 reads the service from a tag, which only its config can name.
	t.Setenv("SITE24X7_ALERT_CONFIG", `{"TagList":{"Service":"Service","Category":"Category","Environment":"Environment"}}`)
	r, err := New()
	if err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob(filepath.Join(samplesDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, f := range files {
		have[strings.TrimSuffix(filepath.Base(f), ".json")] = true
	}
	for _, name := range r.Names() {
		if !have[name] {
			t.Errorf("source %q has no %s/%s.json sample", name, samplesDir, name)
		}
	}

	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		source := strings.TrimSuffix(base, resolvedSuffix)
		resolved := source != base
		t.Run(base, func(t *testing.T) {
			transform, ok := r.Lookup(source)
			if !ok {
				t.Fatalf("sample %s names source %q, which is not in the registry", f, source)
			}
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(raw), sampleToken); n != 1 {
				t.Fatalf("token %q occurs %d times in %s, want exactly once", sampleToken, n, f)
			}

			alerts, err := transform(raw)
			if err != nil {
				t.Fatalf("transform: %v", err)
			}
			if len(alerts) == 0 {
				t.Fatal("no alerts")
			}
			for i, a := range alerts {
				if model.Fingerprint(a) == "" {
					t.Errorf("alert %d: empty fingerprint", i)
				}
				if strings.TrimSpace(a.MetricName) == "" {
					t.Errorf("alert %d: empty metric name", i)
				}
				sev := strings.ToLower(strings.TrimSpace(a.Severity))
				isResolving := sev == "ok" || sev == "clear"
				if resolved && !isResolving {
					t.Errorf("alert %d: severity %q, want ok or clear", i, a.Severity)
				}
				if !resolved && (isResolving || sev == "") {
					t.Errorf("alert %d: severity %q, want a firing severity", i, a.Severity)
				}
			}

			// The harness swaps the token for a per-scenario value to get its own fingerprint.
			swapped, err := transform([]byte(strings.Replace(string(raw), sampleToken, sampleToken+"-x", 1)))
			if err != nil {
				t.Fatalf("transform after token swap: %v", err)
			}
			if len(swapped) == 0 {
				t.Fatal("no alerts after token swap")
			}
			if model.Fingerprint(alerts[0]) == model.Fingerprint(swapped[0]) {
				t.Errorf("replacing %q changed no fingerprint; the token is not in a fingerprinted field", sampleToken)
			}
		})
	}
}
