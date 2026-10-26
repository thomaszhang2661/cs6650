package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestRouter(t *testing.T, n int) http.Handler {
	t.Helper()
	store := NewProductStore()
	seedProducts(store, n)
	return newRouter(store, false, true)
}

func doRequest(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestSearchChecksExactly100Products(t *testing.T) {
	store := NewProductStore()
	seedProducts(store, 100000)

	// A query that matches nothing must still stop after 100 products, and a
	// query that matches everything must not stop early at 20 results.
	for _, q := range []string{"no-such-product", "product"} {
		_, _, checked := store.Search(q, searchCheckLimit, searchResultLimit)
		if checked != searchCheckLimit {
			t.Errorf("Search(%q) checked %d products, want %d", q, checked, searchCheckLimit)
		}
	}
}

func TestSearchMatchesNameAndCategoryIgnoringCase(t *testing.T) {
	store := NewProductStore()
	seedProducts(store, 100000)

	// Every name contains "Product", so all 100 checked products match.
	results, total, _ := store.Search("PRODUCT", searchCheckLimit, searchResultLimit)
	if total != searchCheckLimit || len(results) != searchResultLimit {
		t.Errorf(`"PRODUCT": total=%d results=%d, want %d and %d`,
			total, len(results), searchCheckLimit, searchResultLimit)
	}

	// "electro" appears in no name, only in the category "Electronics".
	results, total, _ = store.Search("electro", searchCheckLimit, searchResultLimit)
	if total == 0 {
		t.Fatal(`"electro" matched nothing, want the Electronics products`)
	}
	for _, p := range results {
		if categoryName(p.CategoryID) != "Electronics" {
			t.Errorf(`"electro" matched %+v, which is not in Electronics`, p)
		}
	}

	if _, total, _ := store.Search("no-such-product", searchCheckLimit, searchResultLimit); total != 0 {
		t.Errorf(`"no-such-product" matched %d products, want 0`, total)
	}
}

func TestSearchEndpoint(t *testing.T) {
	h := newTestRouter(t, 1000)

	w := doRequest(t, h, http.MethodGet, "/products/search?q=Alpha")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", w.Code, w.Body)
	}
	var resp SearchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Products) > searchResultLimit || resp.TotalCount < len(resp.Products) {
		t.Errorf("got %d products with total_count %d", len(resp.Products), resp.TotalCount)
	}
	for _, p := range resp.Products {
		if !strings.Contains(p.Name, "Alpha") {
			t.Errorf("product %q does not contain Alpha", p.Name)
		}
	}
	if !strings.HasSuffix(resp.SearchTime, "ms") {
		t.Errorf("search_time %q, want a value in ms", resp.SearchTime)
	}

	// No match is an empty list, not null.
	w = doRequest(t, h, http.MethodGet, "/products/search?q=zzz")
	if !strings.Contains(w.Body.String(), `"products":[]`) {
		t.Errorf("no-match body %s, want an empty products list", w.Body)
	}

	for _, target := range []string{"/products/search", "/products/search?q=", "/products/search?q=%20"} {
		if w := doRequest(t, h, http.MethodGet, target); w.Code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400", target, w.Code)
		}
	}

	// The static search route must not shadow product lookups.
	if w := doRequest(t, h, http.MethodGet, "/products/1"); w.Code != http.StatusOK {
		t.Errorf("GET /products/1: status %d, want 200", w.Code)
	}
}

func TestHealthToggle(t *testing.T) {
	h := newTestRouter(t, 10)

	if w := doRequest(t, h, http.MethodGet, "/health"); w.Code != http.StatusOK {
		t.Fatalf("initial /health: %d, want 200", w.Code)
	}
	doRequest(t, h, http.MethodPost, "/admin/health?healthy=false")
	if w := doRequest(t, h, http.MethodGet, "/health"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("/health after disabling: %d, want 503", w.Code)
	}
	doRequest(t, h, http.MethodPost, "/admin/health?healthy=true")
	if w := doRequest(t, h, http.MethodGet, "/health"); w.Code != http.StatusOK {
		t.Errorf("/health after re-enabling: %d, want 200", w.Code)
	}
}

func BenchmarkSearch(b *testing.B) {
	store := NewProductStore()
	seedProducts(store, 100000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		store.Search("electronics", searchCheckLimit, searchResultLimit)
	}
}
