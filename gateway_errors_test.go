package gateway

import (
	"bytes"
	"io"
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

// A malformed response can include the offending header line in the
// standard library's body-copy error. Those details must not enter our logs.
func TestInterruptedUpstreamResponseDoesNotLogPrivateTrailer(t *testing.T) {
	const marker = "synthetic-private-trailer"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error("could not create synthetic response")
			return
		}
		defer conn.Close()
		_, err = buffered.WriteString("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: X-Trace\r\n\r\n2\r\nok\r\n0\r\n" + marker + "\r\n\r\n")
		if err != nil {
			t.Error("could not write synthetic response")
			return
		}
		if err := buffered.Flush(); err != nil {
			t.Error("could not flush synthetic response")
		}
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
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)

	req := httptest.NewRequest(http.MethodGet, "/api/check", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	// Direct handler invocation exercises the body-copy failure
	// synchronously; no concurrent log-buffer reads are needed.
	h.ServeHTTP(httptest.NewRecorder(), req)
	if strings.Contains(logs.String(), marker) {
		t.Fatal("private trailer details logged")
	}
	if !strings.Contains(logs.String(), "gateway: proxy response error") {
		t.Fatal("missing generic diagnostic for interrupted response")
	}

	// Exercise the real HTTP server as well: a streaming response that
	// fails must not be reported as a complete successful response.
	logs.Reset()
	server := httptest.NewServer(h)
	request, err := http.NewRequest(http.MethodGet, server.URL+"/api/check", nil)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	res, requestErr := server.Client().Do(request)
	if requestErr == nil {
		_, requestErr = io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
			server.Close()
			t.Fatal("unexpected status or cache policy for interrupted response")
		}
	}
	server.Close()
	if requestErr == nil {
		t.Fatal("interrupted response reported as complete")
	}
	if strings.Contains(logs.String(), marker) || !strings.Contains(logs.String(), "gateway: proxy response error") {
		t.Fatal("unexpected diagnostic for interrupted HTTP response")
	}
}
