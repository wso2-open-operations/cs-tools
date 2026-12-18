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

package alertsource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
)

// TestSamples_AMissingServiceIsADefaultService keeps model.IsDefaultService in step with the transforms: every sample
// whose token is its service is sent again with the service emptied, and the service the transform fills in must be
// empty or one model.IsDefaultService knows, or smart incidents would group every such alert together.
func TestSamples_AMissingServiceIsADefaultService(t *testing.T) {
	t.Setenv("SITE24X7_ALERT_CONFIG", `{"TagList":{"Service":"Service","Category":"Category","Environment":"Environment"}}`)
	r, err := New()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(samplesDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, f := range files {
		base := strings.TrimSuffix(filepath.Base(f), ".json")
		transform, ok := r.Lookup(strings.TrimSuffix(base, resolvedSuffix))
		if !ok {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		alerts, err := transform(raw)
		if err != nil || len(alerts) == 0 || !strings.Contains(alerts[0].Service, sampleToken) {
			continue // the token is not this sample's service
		}
		emptied, err := transform([]byte(strings.Replace(string(raw), sampleToken, "", 1)))
		if err != nil || len(emptied) == 0 {
			t.Errorf("%s with no service: %v (%d alerts)", base, err, len(emptied))
			continue
		}
		if s := emptied[0].Service; s != "" && !model.IsDefaultService(s) {
			t.Errorf("%s with no service gets service %q: add it to model.IsDefaultService", base, s)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no sample has its token as its service")
	}
	t.Logf("%d samples checked", checked)
}
