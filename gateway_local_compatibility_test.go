package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLocalUpstreamAcceptsMixedCaseHostname(t *testing.T) {
	upstream, err := url.Parse("http://LocalHost:9000")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandler(upstream, strings.Repeat("a", 40)); err != nil {
		t.Fatalf("a local hostname should be accepted: %v", err)
	}
}

func TestDirectHandlerForwardsRequestWithoutBody(t *testing.T) {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) != 0 {
			t.Errorf("expected an empty body, got %d bytes (%v)", len(body), err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstreamServer.Close()

	upstream, err := url.Parse(upstreamServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 40)
	gateway, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
	// Embedded callers may construct a request without an http.NoBody sentinel.
	request.Body = nil
	request.Header.Set("Authorization", "Bearer "+token)

	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected 204 from the local upstream, got %d", response.Code)
	}
}

func TestQueryValidationPreservesValidRequests(t *testing.T) {
	var calls atomic.Int32
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.RawQuery != "q=caf%C3%A9&tag=a&tag=b&empty=&literal=%3B" {
			t.Errorf("query unexpectedly changed: %q", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstreamServer.Close()
	upstream, _ := url.Parse(upstreamServer.URL)
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"q=%FF", "%FF=value", "q=%00", "q=%C2%85", "q=%GG", "q=one;two", "q=ok&broken=%FF"} {
		t.Run(query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/jobs?"+query, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != http.StatusBadRequest || res.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("expected private 400, got %d", res.Code)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid query reached upstream %d times", calls.Load())
	}
	req := httptest.NewRequest(http.MethodGet, "/api/jobs?q=caf%C3%A9&tag=a&tag=b&empty=&literal=%3B", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent || calls.Load() != 1 {
		t.Fatalf("valid query rejected: %d calls=%d", res.Code, calls.Load())
	}
}

func TestDirectHandlerRejectsDeclaredBodyLengthMismatch(t *testing.T) {
	var calls atomic.Int32
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstreamServer.Close()
	upstream, _ := url.Parse(upstreamServer.URL)
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name   string
		body   string
		length int64
		want   int
	}{
		{"short", "abc", 4, http.StatusBadRequest},
		{"long", "abc", 2, http.StatusBadRequest},
		{"missing", "", 1, http.StatusBadRequest},
		{"exact", "abc", 3, http.StatusNoContent},
		{"unknown", "abc", -1, http.StatusNoContent},
		{"empty", "", 0, http.StatusNoContent},
	} {
		t.Run(item.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/jobs", strings.NewReader(item.body))
			req.ContentLength = item.length
			req.Header.Set("Authorization", "Bearer "+token)
			before := calls.Load()
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != item.want || res.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("expected %d with no-store, got %d", item.want, res.Code)
			}
			if item.want == http.StatusBadRequest && (calls.Load() != before || strings.TrimSpace(res.Body.String()) != "invalid request body") {
				t.Error("inconsistent body reached upstream or detailed error leaked")
			}
			if item.want == http.StatusNoContent && calls.Load() != before+1 {
				t.Error("valid body did not reach upstream exactly once")
			}
		})
	}
}
