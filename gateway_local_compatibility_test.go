package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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
