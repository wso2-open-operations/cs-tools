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

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
)

const assetUUID = "0190a4b0-1111-4222-8333-444455556666"

type fakeAssetEng struct {
	calls                 int
	org, owner, repo, url string
	number                int
	asset                 engineeringentity.IssueAsset
	err                   error
}

func (f *fakeAssetEng) GetIssueAsset(_ context.Context, org, owner, repo string, number int, u string) (engineeringentity.IssueAsset, error) {
	f.calls++
	f.org, f.owner, f.repo, f.number, f.url = org, owner, repo, number, u
	return f.asset, f.err
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error { c.closed = true; return nil }

// fakeContent is a discussionContentSource: contains answers for every URL, or, when
// only is set, for exactly that URL.
type fakeContent struct {
	contains bool
	only     string
	err      error
}

func (f *fakeContent) ContainsAssetURL(_ context.Context, _, u string) (bool, error) {
	if f.only != "" {
		return u == f.only, f.err
	}
	return f.contains, f.err
}

func newAssetEnv(contains bool) (ProductDiscussionAssetService, *fakeAssetEng, *fakePDRepo, *closeTracker) {
	body := &closeTracker{Reader: strings.NewReader("PNGDATA")}
	eng := &fakeAssetEng{asset: engineeringentity.IssueAsset{Body: body, ContentType: "image/png", Size: 7, Filename: "a.png"}}
	repo := &fakePDRepo{}
	return newProductDiscussionAssetService(eng, repo, internalAccess{}, &fakeContent{contains: contains}), eng, repo, body
}

func assetURL() string { return "https://github.com/user-attachments/assets/" + assetUUID }

func TestProductDiscussionAsset_Served(t *testing.T) {
	svc, eng, _, _ := newAssetEnv(true)
	a, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(a.Body)
	_ = a.Body.Close()
	if string(b) != "PNGDATA" || a.ContentType != "image/png" {
		t.Errorf("body=%q ct=%q", b, a.ContentType)
	}
	// owner, repo and number come from the discussion's link, never from the URL.
	if eng.calls != 1 || eng.org != "example-org" || eng.owner != "example-org" || eng.repo != "is" || eng.number != 42 || eng.url != assetURL() {
		t.Errorf("eng call %+v", eng)
	}
}

func TestProductDiscussionAsset_MatchesHTMLEscapedAmpersand(t *testing.T) {
	signed := "https://private-user-images.githubusercontent.com/1/2-" + assetUUID + ".png?jwt=a&b=c"
	body := &closeTracker{Reader: strings.NewReader("PNGDATA")}
	eng := &fakeAssetEng{asset: engineeringentity.IssueAsset{Body: body, ContentType: "image/png", Size: 7}}
	// The content has the entity, as in raw HTML; the browser sends the decoded URL.
	svc := newProductDiscussionAssetService(eng, &fakePDRepo{}, internalAccess{}, &fakeContent{only: strings.ReplaceAll(signed, "&", "&amp;")})
	a, err := svc.GetGitHubAsset(pwCtx(), pdItem1, signed)
	if err != nil {
		t.Fatal(err)
	}
	_ = a.Body.Close()
	if eng.url != signed {
		t.Errorf("eng got %q, want the decoded URL", eng.url)
	}
}

// Until the live content is wired in, the default source contains no URL: every asset
// request is a 404 and nothing is fetched.
func TestProductDiscussionAsset_FailsClosedByDefault(t *testing.T) {
	eng := &fakeAssetEng{asset: engineeringentity.IssueAsset{Body: &closeTracker{Reader: strings.NewReader("x")}}}
	svc := NewProductDiscussionAssetService(eng, &fakePDRepo{}, internalAccess{})
	_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
	var nf *apierror.NotFoundError
	if !errors.As(err, &nf) || eng.calls != 0 {
		t.Fatalf("err=%v calls=%d, want 404 and no fetch", err, eng.calls)
	}
}

func TestProductDiscussionAsset_Refusals(t *testing.T) {
	var ve *apierror.ValidationError
	var nf *apierror.NotFoundError
	var fb *apierror.ForbiddenError
	var tm *apierror.TooManyRequestsError

	t.Run("url not in discussion", func(t *testing.T) {
		svc, eng, _, _ := newAssetEnv(false)
		_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
		if !errors.As(err, &nf) || eng.calls != 0 {
			t.Fatalf("err=%v calls=%d", err, eng.calls)
		}
	})
	t.Run("repo asset of another repo", func(t *testing.T) {
		svc, eng, _, _ := newAssetEnv(true)
		_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, "https://github.com/other/repo/assets/1/"+assetUUID)
		if !errors.As(err, &ve) || eng.calls != 0 {
			t.Fatalf("err=%v calls=%d", err, eng.calls)
		}
	})
	t.Run("repo asset of the same repo", func(t *testing.T) {
		svc, eng, _, _ := newAssetEnv(true)
		a, err := svc.GetGitHubAsset(pwCtx(), pdItem1, "https://github.com/Example-Org/IS/assets/1/"+assetUUID)
		if err != nil || eng.calls != 1 {
			t.Fatalf("err=%v calls=%d", err, eng.calls)
		}
		_ = a.Body.Close()
	})
	t.Run("files url", func(t *testing.T) {
		svc, eng, _, _ := newAssetEnv(true)
		_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, "https://github.com/user-attachments/files/1/a.zip")
		if !errors.As(err, &ve) || eng.calls != 0 {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("not internal", func(t *testing.T) {
		_, eng, repo, _ := newAssetEnv(true)
		svc := newProductDiscussionAssetService(eng, repo, customerAccess{}, &fakeContent{contains: true})
		_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
		if !errors.As(err, &fb) || eng.calls != 0 {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("bad id", func(t *testing.T) {
		svc, _, _, _ := newAssetEnv(true)
		if _, err := svc.GetGitHubAsset(pwCtx(), "nope", assetURL()); !errors.As(err, &ve) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("discussion not found", func(t *testing.T) {
		svc, eng, repo, _ := newAssetEnv(true)
		repo.targetErr = &apierror.NotFoundError{Msg: "product discussion not found"}
		if _, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL()); !errors.As(err, &nf) || eng.calls != 0 {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("rate limit", func(t *testing.T) {
		svc, _, _, _ := newAssetEnv(true)
		for i := 0; i < 60; i++ {
			a, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
			if err != nil {
				t.Fatalf("call %d: %v", i+1, err)
			}
			_ = a.Body.Close()
		}
		if _, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL()); !errors.As(err, &tm) {
			t.Fatalf("61st call err=%v", err)
		}
	})
}

func TestProductDiscussionAsset_UpstreamMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		check  func(t *testing.T, err error)
	}{
		{"404", 404, func(t *testing.T, err error) {
			var nf *apierror.NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("err=%v", err)
			}
		}},
		{"413", 413, func(t *testing.T, err error) {
			if !errors.Is(err, ErrGitHubAssetTooLarge) {
				t.Fatalf("err=%v", err)
			}
		}},
		{"429", 429, func(t *testing.T, err error) { wantStatus(t, err, http.StatusServiceUnavailable) }},
		{"500", 500, func(t *testing.T, err error) { wantStatus(t, err, http.StatusBadGateway) }},
		{"transport", 0, func(t *testing.T, err error) { wantStatus(t, err, http.StatusBadGateway) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, eng, _, _ := newAssetEnv(true)
			eng.err = &engineeringentity.Error{StatusCode: c.status, Message: "x"}
			_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
			c.check(t, err)
		})
	}
}

func TestProductDiscussionAsset_OverCapClosesBody(t *testing.T) {
	svc, eng, _, body := newAssetEnv(true)
	eng.asset.Size = MaxGitHubAssetBytes + 1
	_, err := svc.GetGitHubAsset(pwCtx(), pdItem1, assetURL())
	if !errors.Is(err, ErrGitHubAssetTooLarge) || !body.closed {
		t.Fatalf("err=%v closed=%v", err, body.closed)
	}
}
