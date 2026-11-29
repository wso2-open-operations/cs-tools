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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-ai-integration-service/internal/emaildomains"
)

type blockingClassifier struct {
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (b *blockingClassifier) Classify(ctx context.Context, domain string) (emaildomains.Result, error) {
	b.calls.Add(1)
	b.entered <- struct{}{}
	<-b.release
	return emaildomains.Result{Domain: domain, Classification: emaildomains.Corporate, Source: emaildomains.SourceModel}, nil
}

func classifyReq() *http.Request {
	return httptest.NewRequest(http.MethodPost, "/ai/email-domains/classify", strings.NewReader(`{"domain":"acme.example"}`))
}

// A saturated handler answers 429 with the service's error body and makes no
// classification (so no DNS lookup or model call); a freed slot works again.
func TestClassifyRefusesWhenSaturated(t *testing.T) {
	bc := &blockingClassifier{entered: make(chan struct{}, maxInFlightClassifications), release: make(chan struct{})}
	h := &EmailDomainHandler{classifier: bc, slots: make(chan struct{}, maxInFlightClassifications)}
	done := make(chan int, maxInFlightClassifications)
	for range maxInFlightClassifications {
		go func() {
			rec := httptest.NewRecorder()
			h.Classify(rec, classifyReq())
			done <- rec.Code
		}()
	}
	for range maxInFlightClassifications {
		<-bc.entered
	}
	rec := httptest.NewRecorder()
	h.Classify(rec, classifyReq())
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != CodeBusy || body.Message == "" {
		t.Errorf("body %q, want {code: %s, message}", rec.Body.String(), CodeBusy)
	}
	if got := bc.calls.Load(); got != maxInFlightClassifications {
		t.Errorf("classifier calls = %d, want %d (none for the refused request)", got, maxInFlightClassifications)
	}
	close(bc.release)
	for range maxInFlightClassifications {
		if code := <-done; code != http.StatusOK {
			t.Errorf("in-flight request got %d, want 200", code)
		}
	}
	bc2 := &blockingClassifier{entered: make(chan struct{}, 1), release: make(chan struct{})}
	close(bc2.release)
	h.classifier = bc2
	rec = httptest.NewRecorder()
	h.Classify(rec, classifyReq())
	if rec.Code != http.StatusOK {
		t.Errorf("after release: status %d, want 200", rec.Code)
	}
}

// A gateway error's text can echo the request; only its status may be logged.
func TestModelErrorForLogKeepsTheGatewayReplyOut(t *testing.T) {
	gateway := fmt.Errorf("model call failed: %w", &anthropic.Error{StatusCode: 502})
	for err, want := range map[error]string{
		gateway:                            "gateway status 502",
		context.DeadlineExceeded:           "timeout",
		errors.New("acme.example refused"): "call failed",
	} {
		if got := modelErrorForLog(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}
