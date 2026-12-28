package cloudclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(Config{
		BaseURL:       srv.URL,
		OrgPath:       "/orgs/{orgId}",
		UserEmailPath: "/users/{userId}/email",
	})
}

func TestGetOrg_ReadsTheOrgRecord(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/orgs/org%2F1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		}
		_, _ = w.Write([]byte(`{"uuid":"org-1","friendlyName":"Acme","handle":"acme"}`))
	})
	org, err := c.GetOrg(context.Background(), "org/1")
	if err != nil || org.UUID != "org-1" || org.FriendlyName != "Acme" || org.Handle != "acme" {
		t.Fatalf("got %+v, %v", org, err)
	}
}

func TestGetUserEmail_ReadsTheEmailAndItsOrg(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/users/user-1/email" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		}
		_, _ = w.Write([]byte(`{"userUuid":"user-1","orgUuid":"org-1","email":"jane@acme.io"}`))
	})
	u, err := c.GetUserEmail(context.Background(), "user-1")
	if err != nil || u.OrgUUID != "org-1" || u.Email != "jane@acme.io" {
		t.Fatalf("got %+v, %v", u, err)
	}
}

func TestStatusesMapToSentinels(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusNotFound:        ErrNotFound,
		http.StatusTooManyRequests: ErrRateLimited,
	} {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		if _, err := c.GetOrg(context.Background(), "x"); !errors.Is(err, want) {
			t.Errorf("status %d: want %v, got %v", status, want, err)
		}
	}
}

func TestErrorsNeverCarryTheReplyBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"email":"secret@acme.io"}`))
	})
	_, err := c.GetUserEmail(context.Background(), "x")
	if err == nil || strings.Contains(err.Error(), "secret@acme.io") {
		t.Fatalf("error leaked the body or was nil: %v", err)
	}
}

func TestLookupOrg_PostsTheHandleInTheBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/orgs/lookup" || r.URL.RawQuery != "" {
			t.Errorf("unexpected request %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content type %q", ct)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 1 || body["handle"] != "acme-corp" {
			t.Errorf("body %v, %v", body, err)
		}
		_, _ = w.Write([]byte(`{"uuid":"org-1","friendlyName":"Acme","handle":"Acme-Corp"}`))
	})
	org, err := c.LookupOrg(context.Background(), "acme-corp")
	if err != nil || org.UUID != "org-1" || org.Handle != "Acme-Corp" {
		t.Fatalf("got %+v, %v", org, err)
	}
}

func TestLookupOrg_StatusesMapToSentinels(t *testing.T) {
	for status, want := range map[int]error{
		http.StatusNotFound:        ErrNotFound,
		http.StatusTooManyRequests: ErrRateLimited,
		http.StatusConflict:        ErrAmbiguous,
	} {
		c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		if _, err := c.LookupOrg(context.Background(), "acme"); !errors.Is(err, want) {
			t.Errorf("status %d: want %v, got %v", status, want, err)
		}
	}
	// A 409 on a GET is not a lookup's ambiguity.
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusConflict) })
	if _, err := c.GetOrg(context.Background(), "x"); err == nil || errors.Is(err, ErrAmbiguous) {
		t.Fatalf("GET 409: %v", err)
	}
}

// Each lookup goes to the Cloud of the organisation's region; none or an unknown one uses the default.
func TestRegionalSendsEachLookupToItsRegionsCloud(t *testing.T) {
	serve := func(name string) *Client {
		return newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"uuid":"` + name + `","friendlyName":"` + name + `","userUuid":"u","orgUuid":"` + name + `","email":"a@` + name + `.example"}`))
		})
	}
	us, eu := serve("us"), serve("eu")
	r := NewRegional(us, map[string]*Client{"us": us, "eu": eu})
	for region, want := range map[string]string{"eu": "eu", " EU ": "eu", "us": "us", "": "us", "apac": "us"} {
		org, err := r.GetOrg(context.Background(), region, "org-1")
		if err != nil || org.FriendlyName != want {
			t.Errorf("GetOrg(%q) = %+v, %v; want the %s Cloud", region, org, err, want)
		}
		user, err := r.GetUserEmail(context.Background(), region, "user-1")
		if err != nil || user.Email != "a@"+want+".example" {
			t.Errorf("GetUserEmail(%q) = %+v, %v; want the %s Cloud", region, user, err, want)
		}
	}
}
