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

package wso2cloud

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// billingServer serves a token (counting the requests and checking Basic auth)
// and answers every API call with api.
func billingServer(t *testing.T, api http.HandlerFunc) (*BillingClient, *atomic.Int32) {
	t.Helper()
	var tokens atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokens.Add(1)
			if u, p, ok := r.BasicAuth(); !ok || u != "id" || p != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"tok","token_type":"Bearer","expires_in":3600}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		api(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := NewBillingClient(BillingConfig{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return c, &tokens
}

// cutShort answers 200 but promises more body than it sends, so reading it fails.
func cutShort(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "10")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, "{}")
}

func TestBillingCall_AWriteWithNoClearAnswerIsUnknown(t *testing.T) {
	for name, api := range map[string]http.HandlerFunc{
		"answer cut short": cutShort,
		"gateway timeout":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusGatewayTimeout) },
		"server error":     func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := billingServer(t, api)
			err := c.UpdateContract(actx(), "org-1", "sub-1", ContractUpdate{ContractEnd: "2027-11-30"})
			if !errors.Is(err, ErrOutcomeUnknown) {
				t.Fatalf("err = %v, want ErrOutcomeUnknown", err)
			}
		})
	}
}

func TestBillingCall_AClearAnswerIsNotUnknown(t *testing.T) {
	t.Run("a refusal", func(t *testing.T) {
		c, _ := billingServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"message":"usage is over the plan's limits"}`)
		})
		err := c.UpdateContract(actx(), "org-1", "sub-1", ContractUpdate{})
		var refused *APIError
		if !errors.As(err, &refused) || errors.Is(err, ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want a refusal", err)
		}
	})
	t.Run("billing saying it did nothing (503)", func(t *testing.T) {
		c, _ := billingServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
		err := c.UpdateContract(actx(), "org-1", "sub-1", ContractUpdate{})
		if !errors.Is(err, ErrBillingUnavailable) || errors.Is(err, ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want ErrBillingUnavailable", err)
		}
	})
	t.Run("a read cut short changes nothing", func(t *testing.T) {
		c, _ := billingServer(t, cutShort)
		_, err := c.ListSubscriptions(actx(), "org-1")
		if err == nil || errors.Is(err, ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want a plain read error", err)
		}
	})
	t.Run("a connection that never opened", func(t *testing.T) {
		c, _ := billingServer(t, func(http.ResponseWriter, *http.Request) {})
		dead := httptest.NewServer(http.NotFoundHandler())
		c.baseURL = dead.URL
		dead.Close()
		err := c.UpdateContract(actx(), "org-1", "sub-1", ContractUpdate{})
		if err == nil || errors.Is(err, ErrOutcomeUnknown) {
			t.Fatalf("err = %v, want a plain connection error", err)
		}
	})
}

func TestBillingCall_ReusesItsTokenAndSendsItByBasicAuth(t *testing.T) {
	c, tokens := billingServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"data":[]}`) })
	for range 3 {
		if _, err := c.ListSubscriptions(actx(), "org-1"); err != nil {
			t.Fatal(err)
		}
	}
	if n := tokens.Load(); n != 1 {
		t.Fatalf("token requests = %d, want 1", n)
	}
}

func TestBillingCall_AStalledTokenEndpointEndsWithTheCallersContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	c, err := NewBillingClient(BillingConfig{BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(actx(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	// A second caller queues behind the first for the token, and also stops at its deadline.
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := c.ListSubscriptions(ctx, "org-1"); done <- err }()
	}
	for range 2 {
		if err := <-done; err == nil {
			t.Fatal("want an error from the stalled token endpoint")
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("callers waited %v, past their 200ms deadline", d)
	}
}
