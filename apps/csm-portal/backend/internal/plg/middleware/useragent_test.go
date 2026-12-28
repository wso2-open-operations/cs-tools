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

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	csm "github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/plg/entityclient"
)

const userAgentHeader = "X-CSM-User-Agent"

// userAgentThrough runs one request through the real csm UserAgent middleware and
// the PLG forwarder, then makes an actual entity-service call through the real
// client, and returns the header that call carried. As with the correlation
// tests, the wire is what is asserted: the value sits in the request context the
// whole time, under a key the PLG client does not read.
func userAgentThrough(t *testing.T, requestUserAgent string, wrap bool) string {
	t.Helper()

	var capture headerCapture
	entity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture.set(r.Header.Get(userAgentHeader))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"products":[]}`))
	}))
	t.Cleanup(entity.Close)

	client := entityclient.New(entityclient.Config{BaseURL: entity.URL})

	var handler http.Handler = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := client.ListProducts(r.Context()); err != nil {
			t.Errorf("entity call failed: %v", err)
		}
	})
	if wrap {
		handler = ForwardUserAgent(handler)
	}
	handler = csm.UserAgent(handler)

	req := httptest.NewRequest(http.MethodGet, "/plg/products", nil)
	req.Header.Del("User-Agent")
	if requestUserAgent != "" {
		req.Header.Set("User-Agent", requestUserAgent)
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)
	return capture.get()
}

func TestForwardUserAgent_ReachesEntityService(t *testing.T) {
	const ua = "Mozilla/5.0 (X11; Linux x86_64) Firefox/126.0"
	if got := userAgentThrough(t, ua, true); got != ua {
		t.Errorf("entity service received User-Agent %q, want %q", got, ua)
	}
}

// What arrives is the value csm's middleware already cleaned, never the raw one.
func TestForwardUserAgent_ForwardsOnlyTheSanitizedValue(t *testing.T) {
	if got := userAgentThrough(t, "bad\nagent", true); got != "bad?agent" {
		t.Errorf("entity service received %q, want the sanitized value", got)
	}
}

func TestForwardUserAgent_NoUserAgentSendsNoHeader(t *testing.T) {
	if got := userAgentThrough(t, "", true); got != "" {
		t.Errorf("a request with no User-Agent forwarded %q, want no header", got)
	}
}

// Pins the bug this exists for: without the forwarder the header is absent.
func TestWithoutTheUserAgentForwarder_NothingArrives(t *testing.T) {
	if got := userAgentThrough(t, "Mozilla/5.0", false); got != "" {
		t.Errorf("without the forwarder the header should be absent, got %q", got)
	}
}
