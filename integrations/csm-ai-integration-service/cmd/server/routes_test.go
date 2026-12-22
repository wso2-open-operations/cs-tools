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

package main

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/emaildomains"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/handler"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/smartincidents"
)

// status sends method path through the service's routes. The handler has no
// generator (no key), so a registered AI route answers 503 not_configured
// and an unregistered one 404.
func status(t *testing.T, method, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	classifier := emaildomains.NewClassifier(emaildomains.NewLists(), net.DefaultResolver, time.Second, nil, "", 0)
	newMux(handler.NewDashboardHandler(nil), handler.NewEmailDomainHandler(classifier),
		handler.NewSmartIncidentHandler(smartincidents.NewAnalyzer(nil, "", 0))).
		ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(`{"prompt":"p"}`)))
	return rec.Code
}

func TestRoutes(t *testing.T) {
	if got := status(t, http.MethodGet, "/health"); got != http.StatusOK {
		t.Errorf("/health = %d, want 200", got)
	}
	if got := status(t, http.MethodPost, "/ai/dashboards/generate"); got != http.StatusServiceUnavailable {
		t.Errorf("generate = %d, want 503 from the handler (registered, no key)", got)
	}
	if got := status(t, http.MethodPost, "/ai/email-domains/classify"); got != http.StatusBadRequest {
		t.Errorf("classify = %d, want 400 from the handler (registered, wrong body)", got)
	}
	if got := status(t, http.MethodPost, "/ai/smart-incidents/analyse"); got != http.StatusBadRequest {
		t.Errorf("analyse = %d, want 400 from the handler (registered, wrong body)", got)
	}
	if got := status(t, http.MethodPost, "/ai/dashboards/unknown"); got != http.StatusNotFound {
		t.Errorf("an unregistered path = %d, want 404", got)
	}
}

// openAPIOperations reads openapi.yaml's paths as "METHOD /path" (method upper
// case). The file is read as text: a path is a line "  /path:" under "paths:",
// and its operations are the lines "    get:", "    post:", ... below it.
func openAPIOperations(t *testing.T) map[string]bool {
	t.Helper()
	f, err := os.Open("../../openapi.yaml")
	if err != nil {
		t.Fatalf("open openapi.yaml: %v", err)
	}
	defer f.Close()
	ops := map[string]bool{}
	inPaths, path := false, ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":"):
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
		case inPaths && path != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			switch m := strings.TrimSuffix(strings.TrimSpace(line), ":"); m {
			case "get", "put", "post", "delete", "patch":
				ops[strings.ToUpper(m)+" "+path] = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read openapi.yaml: %v", err)
	}
	return ops
}

// TestRoutesInOpenAPI: Choreo's gateway publishes openapi.yaml and answers 404
// for an operation it does not list, so a route missing there never reaches
// the service once deployed (the smart incident analysis did, 2026-12-18).
func TestRoutesInOpenAPI(t *testing.T) {
	ops := openAPIOperations(t)
	served := map[string]bool{}
	for _, rt := range routes(nil, nil, nil) {
		served[rt.pattern] = true
		if !ops[rt.pattern] {
			t.Errorf("%s is served but not in openapi.yaml: the gateway would answer 404", rt.pattern)
		}
	}
	for op := range ops {
		if !served[op] {
			t.Errorf("openapi.yaml lists %s, which the service does not serve", op)
		}
	}
}
