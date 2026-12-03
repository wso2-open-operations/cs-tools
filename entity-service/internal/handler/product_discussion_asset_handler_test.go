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

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

type assetStubSvc struct {
	asset  engineeringentity.IssueAsset
	err    error
	gotID  string
	gotURL string
}

func (s *assetStubSvc) GetGitHubAsset(_ context.Context, id, u string) (engineeringentity.IssueAsset, error) {
	s.gotID, s.gotURL = id, u
	return s.asset, s.err
}

func getAsset(svc *assetStubSvc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/product-work-items/pd1/github-assets?url="+url.QueryEscape("https://github.com/user-attachments/assets/x"), nil)
	r.SetPathValue("id", "pd1")
	NewProductDiscussionAssetHandler(svc).GetGitHubAsset(w, r)
	return w
}

func TestProductDiscussionAssetHandler_Success(t *testing.T) {
	svc := &assetStubSvc{asset: engineeringentity.IssueAsset{
		Body: io.NopCloser(strings.NewReader("PNG")), ContentType: "image/png", Size: 3, Filename: "a\"b/c\r\n.png"}}
	w := getAsset(svc)
	if w.Code != 200 || w.Body.String() != "PNG" || svc.gotID != "pd1" || svc.gotURL != "https://github.com/user-attachments/assets/x" {
		t.Fatalf("code=%d body=%q id=%q url=%q", w.Code, w.Body.String(), svc.gotID, svc.gotURL)
	}
	h := w.Header()
	if h.Get("Content-Type") != "image/png" || h.Get("Content-Length") != "3" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "private, no-store" ||
		h.Get("Content-Disposition") != `attachment; filename=abc.png` {
		t.Errorf("headers %v", h)
	}
}

func TestProductDiscussionAssetHandler_DefaultsAndUnknownSize(t *testing.T) {
	svc := &assetStubSvc{asset: engineeringentity.IssueAsset{Body: io.NopCloser(strings.NewReader("x")), Size: -1}}
	w := getAsset(svc)
	h := w.Header()
	if h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Length") != "" || h.Get("Content-Disposition") != "attachment" ||
		h.Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("headers %v", h)
	}
}

func TestProductDiscussionAssetHandler_Errors(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		status     int
		retryAfter string
	}{
		{"too large", service.ErrGitHubAssetTooLarge, 413, ""},
		{"rate limited", &service.UpstreamFailureError{Status: 503, Msg: "later", RetryAfter: 30 * time.Second}, 503, "30"},
		{"bad gateway", &service.UpstreamFailureError{Status: 502, Msg: "failed"}, 502, ""},
		{"not found", &apierror.NotFoundError{Msg: "asset not found"}, 404, ""},
		{"validation", &apierror.ValidationError{Msg: "bad"}, 400, ""},
		{"forbidden", &apierror.ForbiddenError{Msg: "no"}, 403, ""},
		{"too many", &apierror.TooManyRequestsError{Msg: "slow"}, 429, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := getAsset(&assetStubSvc{err: c.err})
			if w.Code != c.status || w.Header().Get("Retry-After") != c.retryAfter {
				t.Fatalf("code=%d retry=%q body=%s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
			}
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// An asset with no Content-Length that runs past the cap is not sent as a truncated 200:
// the handler streams exactly the cap, then aborts the connection.
func TestProductDiscussionAssetHandler_UnknownSizeOverCapAborts(t *testing.T) {
	body := io.LimitReader(zeroReader{}, service.MaxGitHubAssetBytes+1)
	svc := &assetStubSvc{asset: engineeringentity.IssueAsset{Body: io.NopCloser(body), Size: -1}}
	var w *httptest.ResponseRecorder
	func() {
		defer func() {
			if rec := recover(); rec != http.ErrAbortHandler { //nolint:errorlint // sentinel
				t.Errorf("recover() = %v, want http.ErrAbortHandler", rec)
			}
		}()
		w = httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/product-work-items/pd1/github-assets?url=x", nil)
		r.SetPathValue("id", "pd1")
		NewProductDiscussionAssetHandler(svc).GetGitHubAsset(w, r)
	}()
	if int64(w.Body.Len()) != service.MaxGitHubAssetBytes {
		t.Errorf("streamed %d bytes, want %d", w.Body.Len(), service.MaxGitHubAssetBytes)
	}
}

// An asset of exactly the cap with no Content-Length is served whole.
func TestProductDiscussionAssetHandler_UnknownSizeAtCap(t *testing.T) {
	body := io.LimitReader(zeroReader{}, service.MaxGitHubAssetBytes)
	w := getAsset(&assetStubSvc{asset: engineeringentity.IssueAsset{Body: io.NopCloser(body), Size: -1}})
	if w.Code != 200 || int64(w.Body.Len()) != service.MaxGitHubAssetBytes {
		t.Errorf("code=%d len=%d", w.Code, w.Body.Len())
	}
}
