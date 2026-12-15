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
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend-v2/internal/middleware"
)

// fakeProductEntity serves a fixed catalogue with entity-service's own
// filtering and paging (classes and searchQuery applied before offset/limit,
// total and hasMore over the filtered set) and records calls.
type fakeProductEntity struct {
	catalogue []entity.ProductView
	maxLimit  int
	calls     []entity.SearchProductsRequest
}

func (f *fakeProductEntity) SearchProducts(_ context.Context, req entity.SearchProductsRequest) (entity.SearchProductsResponse, error) {
	f.calls = append(f.calls, req)
	var matched []entity.ProductView
	for _, p := range f.catalogue {
		if len(req.Classes) > 0 && (p.Class == nil || !slices.Contains(req.Classes, *p.Class)) {
			continue
		}
		if req.SearchQuery == "" || strings.Contains(strings.ToLower(p.Name), strings.ToLower(req.SearchQuery)) {
			matched = append(matched, p)
		}
	}
	limit := req.Pagination.Limit
	if f.maxLimit > 0 && limit > f.maxLimit {
		limit = f.maxLimit
	}
	start := req.Pagination.Offset
	if start > len(matched) {
		start = len(matched)
	}
	end := start + limit
	if end > len(matched) {
		end = len(matched)
	}
	return entity.SearchProductsResponse{
		Products: matched[start:end],
		Total:    len(matched),
		Limit:    limit,
		Offset:   start,
		HasMore:  end < len(matched),
	}, nil
}

func (f *fakeProductEntity) SearchProductVersions(_ context.Context, _ string, _ entity.SearchProductVersionsRequest) (entity.SearchProductVersionsResponse, error) {
	return entity.SearchProductVersionsResponse{}, nil
}

func prodView(id, name, class string) entity.ProductView {
	return entity.ProductView{ID: id, Name: name, Class: &class}
}

// mixedCatalogue interleaves service and internal_app rows among software
// rows: every other product is software (the only customer-visible class),
// every 4th is a service product and every 4th, offset by two, internal_app.
func mixedCatalogue(n int) []entity.ProductView {
	out := make([]entity.ProductView, 0, n)
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0, 2:
			out = append(out, prodView(fmt.Sprintf("p%03d", i), fmt.Sprintf("Product %03d", i), "software"))
		case 1:
			out = append(out, prodView(fmt.Sprintf("p%03d", i), fmt.Sprintf("Sample Cloud %03d", i), "service"))
		default:
			out = append(out, prodView(fmt.Sprintf("p%03d", i), fmt.Sprintf("Secret Tool %03d", i), "internal_app"))
		}
	}
	return out
}

func doProducts(t *testing.T, h http.HandlerFunc, method, target, body string, authed bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if authed {
		req = req.WithContext(middleware.WithUserInfo(req.Context(), &middleware.UserInfo{UserID: "00000000-0000-0000-0000-000000000000"}))
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func decodeProducts(t *testing.T, rec *httptest.ResponseRecorder) dto.SearchProductsResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out dto.SearchProductsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func assertNoInternalApp(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	b := strings.ToLower(rec.Body.String())
	if strings.Contains(b, "internal_app") || strings.Contains(b, "secret tool") || strings.Contains(b, `"service"`) || strings.Contains(b, "sample cloud") {
		t.Fatalf("internal_app or service product leaked: %s", rec.Body.String())
	}
}

// Raw JSON keys of the compatibility response shape.
func TestProducts_ResponseShapeUnchanged(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(8)})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"GET":  doProducts(t, h.GetProducts, "GET", "/products?class=product_model", "", true),
		"POST": doProducts(t, h.SearchProducts, "POST", "/products/search", `{"pagination":{"offset":0,"limit":10},"class":"product_model"}`, true),
	} {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, k := range []string{"products", "totalRecords", "limit", "offset", "hasMore"} {
			if _, ok := raw[k]; !ok {
				t.Errorf("%s: response is missing %q", name, k)
			}
		}
		if len(raw) != 5 {
			t.Errorf("%s: response has %d keys, want 5", name, len(raw))
		}
	}
}

func TestGetProducts_ClassFiltersBeforePagination(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(80)} // 40 visible
	h := NewProductHandler(f)

	// Walk every page the way the dropdown does: each full page must be
	// full (10), only the last may be short, and nothing is lost.
	seen := map[string]bool{}
	for offset := 0; ; offset += 10 {
		rec := doProducts(t, h.GetProducts, "GET", fmt.Sprintf("/products?class=product_model&offset=%d&limit=10", offset), "", true)
		assertNoInternalApp(t, rec)
		got := decodeProducts(t, rec)
		if got.TotalRecords != 40 {
			t.Fatalf("totalRecords = %d, want 40 (filtered)", got.TotalRecords)
		}
		if got.Offset != offset || got.Limit != 10 {
			t.Fatalf("offset/limit = %d/%d", got.Offset, got.Limit)
		}
		for _, p := range got.Products {
			seen[p.ID] = true
		}
		if offset+10 < 40 && (len(got.Products) != 10 || !got.HasMore) {
			t.Fatalf("offset %d: len=%d hasMore=%v, want a full page with hasMore", offset, len(got.Products), got.HasMore)
		}
		if !got.HasMore {
			break
		}
	}
	if len(seen) != 40 {
		t.Fatalf("saw %d distinct products, want 40", len(seen))
	}
}

func TestGetProducts_NoClassStillExcludesInternalApp(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(8)})
	rec := doProducts(t, h.GetProducts, "GET", "/products", "", true)
	assertNoInternalApp(t, rec)
	if got := decodeProducts(t, rec); len(got.Products) != 4 || got.TotalRecords != 4 {
		t.Fatalf("got %d products / total %d, want 4 / 4", len(got.Products), got.TotalRecords)
	}
}

func TestGetProducts_TamperedQuery(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(40)})
	for _, class := range []string{"internal_app", "INTERNAL_APP", "Internal%20App", "%20internal_app%20", "nonsense", "software%2Cinternal_app", "service", "SERVICE", "software%2Cservice"} {
		rec := doProducts(t, h.GetProducts, "GET", "/products?class="+class, "", true)
		assertNoInternalApp(t, rec)
		if got := decodeProducts(t, rec); len(got.Products) != 0 {
			t.Errorf("class=%s: got %d products, want 0", class, len(got.Products))
		}
	}
	for _, q := range []string{"offset=-1", "limit=0", "limit=-5", "offset=abc", "limit=99999999999999999999"} {
		if rec := doProducts(t, h.GetProducts, "GET", "/products?"+q, "", true); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, rec.Code)
		}
	}
	// An oversized limit is capped, not honoured.
	if got := decodeProducts(t, doProducts(t, h.GetProducts, "GET", "/products?limit=100000", "", true)); got.Limit != 100 {
		t.Errorf("limit = %d, want capped to 100", got.Limit)
	}
	if rec := doProducts(t, h.GetProducts, "GET", "/products", "", false); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated status = %d", rec.Code)
	}
}

func TestSearchProducts_FilteredPaginationBoundaries(t *testing.T) {
	// 80 products, 40 visible, upstream page size forced small to prove the loop.
	cases := []struct {
		offset, limit, wantLen int
		wantMore               bool
	}{
		{0, 10, 10, true},
		{30, 10, 10, false},                  // exact last page
		{35, 10, 5, false},                   // short last page
		{40, 10, 0, false},                   // offset at the end
		{500, 10, 0, false},                  // far past the end
		{9223372036854775807, 100, 0, false}, // max int64 offset must not overflow
	}
	for _, c := range cases {
		body := fmt.Sprintf(`{"pagination":{"offset":%d,"limit":%d},"class":"product_model"}`, c.offset, c.limit)
		rec := doProducts(t, NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(80), maxLimit: 25}).SearchProducts, "POST", "/products/search", body, true)
		assertNoInternalApp(t, rec)
		got := decodeProducts(t, rec)
		if len(got.Products) != c.wantLen || got.HasMore != c.wantMore || got.TotalRecords != 40 {
			t.Errorf("offset=%d limit=%d: len=%d more=%v total=%d", c.offset, c.limit, len(got.Products), got.HasMore, got.TotalRecords)
		}
	}
}

func TestSearchProducts_ClassVariantsAllYieldVisibleSet(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"class":""}`,
		`{"class":"product_model"}`,
		`{"class":"Product Model"}`,
		`{"class":" PRODUCT_MODEL "}`,
		`{"class":"software"}`,
		`{"class":" SOFTWARE "}`,
		`{"pagination":{"offset":0,"limit":100}}`,
	} {
		h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(40)})
		rec := doProducts(t, h.SearchProducts, "POST", "/products/search", body, true)
		assertNoInternalApp(t, rec)
		if got := decodeProducts(t, rec); got.TotalRecords != 20 {
			t.Errorf("%s: total = %d, want 20", body, got.TotalRecords)
		}
	}
}

func TestSearchProducts_DefaultsWhenPaginationAbsent(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(40)})
	got := decodeProducts(t, doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true))
	if got.Limit != 10 || got.Offset != 0 || len(got.Products) != 10 || !got.HasMore {
		t.Fatalf("got %+v", got)
	}
}

func TestSearchProducts_TamperedBodies(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(40)}
	h := NewProductHandler(f)

	// class variants that must never widen the result: all rejected with 400.
	for _, class := range []string{"internal_app", "INTERNAL_APP", "Internal App", " internal_app ", "internal-app", "nonsense", "software,internal_app", "*", "all", "service", "SERVICE", " Service ", "software,service"} {
		body, _ := json.Marshal(map[string]any{"class": class})
		rec := doProducts(t, h.SearchProducts, "POST", "/products/search", string(body), true)
		assertNoInternalApp(t, rec)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("class %q: status = %d, want 400", class, rec.Code)
		}
	}

	// searchQuery matching an internal_app or service name only finds nothing.
	for _, q := range []string{"Secret Tool", "secret", "SECRET TOOL 003", "Sample Cloud", "sample cloud 001"} {
		body, _ := json.Marshal(map[string]any{"searchQuery": q})
		rec := doProducts(t, h.SearchProducts, "POST", "/products/search", string(body), true)
		assertNoInternalApp(t, rec)
		if got := decodeProducts(t, rec); len(got.Products) != 0 || got.TotalRecords != 0 {
			t.Errorf("searchQuery %q: %+v", q, got)
		}
	}
	// ...and a query matching both kinds returns only the visible ones.
	rec := doProducts(t, h.SearchProducts, "POST", "/products/search", `{"searchQuery":"003"}`, true)
	assertNoInternalApp(t, rec)

	bad := map[string]string{
		"negative offset":    `{"pagination":{"offset":-1,"limit":10}}`,
		"negative limit":     `{"pagination":{"offset":0,"limit":-1}}`,
		"limit over cap":     `{"pagination":{"offset":0,"limit":101}}`,
		"huge limit":         `{"pagination":{"offset":0,"limit":99999999999999999999}}`,
		"huge offset":        `{"pagination":{"offset":99999999999999999999,"limit":10}}`,
		"float limit":        `{"pagination":{"offset":0,"limit":1.5}}`,
		"string limit":       `{"pagination":{"offset":0,"limit":"10"}}`,
		"class number":       `{"class":5}`,
		"class array":        `{"class":["software"]}`,
		"class null object":  `{"class":{"a":1}}`,
		"searchQuery number": `{"searchQuery":5}`,
		"pagination string":  `{"pagination":"x"}`,
		"extra field":        `{"class":"software","includeInternal":true}`,
		"extra pagination":   `{"pagination":{"offset":0,"limit":10,"all":true}}`,
		"not an object":      `[]`,
		"trailing document":  `{} {}`,
		"not json":           `nope`,
		"long searchQuery":   `{"searchQuery":"` + strings.Repeat("a", 201) + `"}`,
	}
	for name, body := range bad {
		rec := doProducts(t, h.SearchProducts, "POST", "/products/search", body, true)
		assertNoInternalApp(t, rec)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}

	// Oversized body is refused outright.
	rec = doProducts(t, h.SearchProducts, "POST", "/products/search", `{"searchQuery":"`+strings.Repeat("a", maxRequestBodyBytes+1)+`"}`, true)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: status = %d, want 413", rec.Code)
	}

	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated status = %d", rec.Code)
	}
}

func TestProducts_UpstreamRequestCarriesVisibleClasses(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(8)}
	h := NewProductHandler(f)
	doProducts(t, h.SearchProducts, "POST", "/products/search", `{"pagination":{"offset":20,"limit":5},"class":"software"}`, true)
	doProducts(t, h.GetProducts, "GET", "/products?offset=3&limit=7", "", true)
	if len(f.calls) != 2 {
		t.Fatalf("upstream calls = %d, want 1 per request", len(f.calls))
	}
	if c := f.calls[0]; !slices.Equal(c.Classes, []string{"software"}) || c.Pagination.Offset != 20 || c.Pagination.Limit != 5 {
		t.Errorf("POST upstream request = %+v", c)
	}
	if c := f.calls[1]; !slices.Equal(c.Classes, []string{"software"}) || c.Pagination.Offset != 3 || c.Pagination.Limit != 7 {
		t.Errorf("GET upstream request = %+v", c)
	}
}

// ignoringClassesEntity behaves like an entity-service that predates the
// classes field: it returns the unfiltered page.
type ignoringClassesEntity struct{ fakeProductEntity }

func (f *ignoringClassesEntity) SearchProducts(ctx context.Context, req entity.SearchProductsRequest) (entity.SearchProductsResponse, error) {
	req.Classes = nil
	return f.fakeProductEntity.SearchProducts(ctx, req)
}

func TestProducts_UpstreamIgnoringClassesFailsClosed(t *testing.T) {
	h := NewProductHandler(&ignoringClassesEntity{fakeProductEntity{catalogue: mixedCatalogue(8)}})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"GET":  doProducts(t, h.GetProducts, "GET", "/products", "", true),
		"POST": doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true),
	} {
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status = %d, want 500", name, rec.Code)
		}
		assertNoInternalApp(t, rec)
		if b := rec.Body.String(); strings.Contains(b, "Product 0") || strings.Contains(b, `"products"`) {
			t.Errorf("%s: body carries product data: %s", name, b)
		}
	}
}

// rejectingEntity behaves like an entity-service that decodes strictly and
// does not know the classes field.
type rejectingEntity struct{ fakeProductEntity }

func (rejectingEntity) SearchProducts(context.Context, entity.SearchProductsRequest) (entity.SearchProductsResponse, error) {
	return entity.SearchProductsResponse{}, apierror.NewUpstreamError(http.StatusBadRequest, []byte(`{"message":"unknown field"}`))
}

func TestProducts_UpstreamRejectingClassesIsForwardedAs400(t *testing.T) {
	h := NewProductHandler(&rejectingEntity{})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"GET":  doProducts(t, h.GetProducts, "GET", "/products", "", true),
		"POST": doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true),
	} {
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown field") {
			t.Errorf("%s: status = %d body = %s, want 400 with the upstream message", name, rec.Code, rec.Body.String())
		}
	}
}

func TestProducts_FilteredUpstreamPageStillServed(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(8)})
	if got := decodeProducts(t, doProducts(t, h.GetProducts, "GET", "/products", "", true)); len(got.Products) != 4 {
		t.Errorf("GET: %d products, want 4", len(got.Products))
	}
	if got := decodeProducts(t, doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true)); len(got.Products) != 4 {
		t.Errorf("POST: %d products, want 4", len(got.Products))
	}
}

func TestGetProducts_UnknownClassIsEmptyPageWithoutUpstreamCall(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(8)}
	rec := doProducts(t, NewProductHandler(f).GetProducts, "GET", "/products?class=nonsense&offset=2&limit=5", "", true)
	got := decodeProducts(t, rec)
	if len(f.calls) != 0 || got.Products == nil || len(got.Products) != 0 || got.TotalRecords != 0 || got.HasMore || got.Offset != 2 || got.Limit != 5 {
		t.Fatalf("calls=%d got=%+v", len(f.calls), got)
	}
	if !strings.Contains(rec.Body.String(), `"products":[]`) {
		t.Errorf("products must serialize as [], got %s", rec.Body.String())
	}
}

func TestProductRoutesDoNotConflictOnServeMux(t *testing.T) {
	mux := http.NewServeMux()
	h := NewProductHandler(&fakeProductEntity{})
	ok := func(http.ResponseWriter, *http.Request) {}
	mux.HandleFunc("GET /products", h.GetProducts)
	mux.HandleFunc("POST /products/search", h.SearchProducts)
	mux.HandleFunc("POST /products/{id}/versions/search", h.SearchProductVersions)
	mux.HandleFunc("POST /products/vulnerabilities/search", ok)
	mux.HandleFunc("GET /products/vulnerabilities/{id}", ok)
	mux.HandleFunc("GET /products/vulnerabilities/meta", ok)
}

func TestSearchProducts_SearchQueryLengthCap(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(8)})
	atCap := `{"searchQuery":"` + strings.Repeat("a", maxProductsSearchQueryLen) + `"}`
	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", atCap, true); rec.Code != http.StatusOK {
		t.Errorf("at cap: status = %d", rec.Code)
	}
	over := `{"searchQuery":"` + strings.Repeat("a", maxProductsSearchQueryLen+1) + `"}`
	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", over, true); rec.Code != http.StatusBadRequest {
		t.Errorf("over cap: status = %d, want 400", rec.Code)
	}
}

type failingProductEntity struct{ n int }

func (f *failingProductEntity) SearchProducts(context.Context, entity.SearchProductsRequest) (entity.SearchProductsResponse, error) {
	f.n++
	return entity.SearchProductsResponse{}, fmt.Errorf("upstream down")
}
func (f *failingProductEntity) SearchProductVersions(context.Context, string, entity.SearchProductVersionsRequest) (entity.SearchProductVersionsResponse, error) {
	return entity.SearchProductVersionsResponse{}, nil
}

func TestProducts_UpstreamFailureIsNotAnEmptyPage(t *testing.T) {
	h := NewProductHandler(&failingProductEntity{})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"GET":  doProducts(t, h.GetProducts, "GET", "/products", "", true),
		"POST": doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true),
	} {
		if rec.Code < 500 {
			t.Errorf("%s: status = %d, want a 5xx", name, rec.Code)
		}
	}
}

func TestSearchProducts_SearchQueryIsTrimmedAndNameMatched(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(40)}
	h := NewProductHandler(f)
	got := decodeProducts(t, doProducts(t, h.SearchProducts, "POST", "/products/search", `{"searchQuery":"  product 00  "}`, true))
	if got.TotalRecords != 5 { // Product 000 to 009 match; odd ones are service or internal_app
		t.Fatalf("total = %d, want 8", got.TotalRecords)
	}
	if len(f.calls) != 1 || f.calls[0].SearchQuery != "product 00" {
		t.Errorf("upstream query = %+v, want the trimmed term", f.calls)
	}
	// Whitespace-only is the same as no search.
	if got := decodeProducts(t, doProducts(t, h.SearchProducts, "POST", "/products/search", `{"searchQuery":"   "}`, true)); got.TotalRecords != 20 {
		t.Errorf("blank query total = %d, want 20", got.TotalRecords)
	}
}

func TestSearchProducts_SearchQueryCapCountsCharactersNotBytes(t *testing.T) {
	h := NewProductHandler(&fakeProductEntity{catalogue: mixedCatalogue(8)})
	// "é" is 2 bytes: 200 of them are 400 bytes but exactly 200 characters.
	ok := `{"searchQuery":"` + strings.Repeat("é", maxProductsSearchQueryLen) + `"}`
	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", ok, true); rec.Code != http.StatusOK {
		t.Errorf("200 multibyte characters: status = %d, want 200", rec.Code)
	}
	over := `{"searchQuery":"` + strings.Repeat("é", maxProductsSearchQueryLen+1) + `"}`
	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", over, true); rec.Code != http.StatusBadRequest {
		t.Errorf("201 multibyte characters: status = %d, want 400", rec.Code)
	}
	// Four-byte characters (outside the BMP) count once each as well.
	emoji := `{"searchQuery":"` + strings.Repeat("😀", maxProductsSearchQueryLen) + `"}`
	if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", emoji, true); rec.Code != http.StatusOK {
		t.Errorf("200 four-byte characters: status = %d, want 200", rec.Code)
	}
}

// A service-class row returned upstream is as unacceptable as internal_app:
// the guard fails closed on anything that is not software.
func TestProducts_GuardRejectsEveryNonSoftwareClass(t *testing.T) {
	for _, class := range []string{"service", "SERVICE", "internal_app", "product_model", "", "unknown"} {
		f := &ignoringClassesEntity{fakeProductEntity{catalogue: []entity.ProductView{
			prodView("a", "Sample Software", "software"),
			prodView("b", "Sample Other", class),
		}}}
		h := NewProductHandler(f)
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"GET":  doProducts(t, h.GetProducts, "GET", "/products", "", true),
			"POST": doProducts(t, h.SearchProducts, "POST", "/products/search", `{}`, true),
		} {
			if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "Sample") {
				t.Errorf("class %q %s: status = %d body = %s, want 500 with no product data", class, name, rec.Code, rec.Body.String())
			}
		}
	}
	// A nil class is not software either.
	f := &ignoringClassesEntity{fakeProductEntity{catalogue: []entity.ProductView{{ID: "c", Name: "Sample Unclassified"}}}}
	if rec := doProducts(t, NewProductHandler(f).GetProducts, "GET", "/products", "", true); rec.Code != http.StatusInternalServerError {
		t.Errorf("nil class: status = %d, want 500", rec.Code)
	}
}

// Rejected hints never reach entity-service.
func TestSearchProducts_RejectedClassMakesNoUpstreamCall(t *testing.T) {
	f := &fakeProductEntity{catalogue: mixedCatalogue(8)}
	h := NewProductHandler(f)
	for _, class := range []string{"service", "SERVICE", "internal_app", "software,service", "unknown"} {
		body, _ := json.Marshal(map[string]any{"class": class})
		if rec := doProducts(t, h.SearchProducts, "POST", "/products/search", string(body), true); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "product_model or software") {
			t.Errorf("class %q: status = %d body = %s", class, rec.Code, rec.Body.String())
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("upstream calls = %d, want 0", len(f.calls))
	}
}
