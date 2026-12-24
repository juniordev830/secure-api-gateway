package gateway

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestUnavailableUpstreamDoesNotLogPrivateNetworkDetails(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	address := upstream.Listener.Addr().String()
	upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 40)
	h, err := NewHandler(u, token)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	req := httptest.NewRequest(http.MethodGet, "/api/private?note=synthetic-secret", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	if response.Code != http.StatusBadGateway || response.Header().Get("Cache-Control") != "no-store" || response.Body.String() != "upstream unavailable\n" {
		t.Fatalf("expected generic non-cacheable 502, got %d %q %q", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	if strings.Contains(logs.String(), address) || strings.Contains(logs.String(), "synthetic-secret") {
		t.Fatal("private connection details logged")
	}
}

func TestUpstreamServiceUnavailableResponseStillForwarded(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "12")
		http.Error(w, "maintenance", http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 40)
	h, err := NewHandler(u, token)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/check", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	if response.Code != 503 || response.Header().Get("Retry-After") != "12" || response.Body.String() != "maintenance\n" {
		t.Fatal("upstream response should pass unchanged")
	}
}
