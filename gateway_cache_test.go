package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestProtectedResponsesNeverAllowCaching(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Cache-Control", "public, max-age=3600")
		w.Header().Add("Cache-Control", "s-maxage=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("synthetic result"))
	}))
	defer upstream.Close()
	target, _ := url.Parse(upstream.URL)
	token := strings.Repeat("t", 40)
	h, err := NewHandler(target, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, auth, route string
		status            int
	}{
		{"authorized", "Bearer " + token, "/api/check", 200},
		{"unauthorized", "", "/api/check", 401},
		{"invalid route", "Bearer " + token, "/api/../api/check", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tc.route, nil)
			if tc.auth != "" {
				r.Header.Set("Authorization", tc.auth)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status = %d", w.Code)
			}
			if v := w.Header().Values("Cache-Control"); len(v) != 1 || v[0] != "no-store" {
				t.Fatalf("protected response cache policy = %q", v)
			}
		})
	}
	health := httptest.NewRecorder()
	h.ServeHTTP(health, httptest.NewRequest("GET", "/health", nil))
	if health.Code != 200 || health.Header().Get("Cache-Control") != "" {
		t.Fatal("health behavior changed")
	}
}

func TestGatewayLoopbackSmoke(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.URL.Path != "/api/check" {
			http.Error(w, "invalid request", 400)
			return
		}
		w.Header().Set("Cache-Control", "public")
		_, _ = w.Write([]byte("fictional response"))
	}))
	defer upstream.Close()
	target, _ := url.Parse(upstream.URL)
	token := strings.Repeat("t", 40)
	h, err := NewHandler(target, token)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	// Five batches plus one warm-up, each of ten requests, respect the
	// 60-request window. Measure the real authenticated HTTP round trip.
	samples := make([]time.Duration, 0, 5)
	for batch := 0; batch < 6; batch++ {
		started := time.Now()
		for request := 0; request < 10; request++ {
			req, _ := http.NewRequest("GET", server.URL+"/api/check", nil)
			// Exercise the multi-space scheme over actual HTTP, not only a
			// direct handler call. The upstream must still see no token.
			req.Header.Set("Authorization", "Bearer   "+token)
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != 200 || string(body) != "fictional response" || res.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("invalid response")
			}
		}
		if batch > 0 {
			samples = append(samples, time.Since(started)/10)
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	t.Logf("Proxy local: mediana de cinco lotes de 10, %s/request", samples[2])
}

func BenchmarkGatewayHealth(b *testing.B) {
	target, _ := url.Parse("http://127.0.0.1:9000")
	h, err := NewHandler(target, strings.Repeat("t", 40))
	if err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/health", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			b.Fatal("health failed")
		}
	}
}

func TestProxyDiscardsLateCacheTrailers(t *testing.T) {
	for _, announced := range []bool{true, false} {
		t.Run(fmt.Sprintf("announced=%t", announced), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Trailer", "X-Synthetic-Trailer")
				if announced {
					w.Header().Add("Trailer", "Cache-Control")
				}
				w.WriteHeader(200)
				_, _ = w.Write([]byte("fictional"))
				if announced {
					w.Header().Set("Cache-Control", "public")
				} else {
					w.Header().Set(http.TrailerPrefix+"Cache-Control", "public")
				}
				w.Header().Set("X-Synthetic-Trailer", "ok")
			}))
			defer upstream.Close()
			target, _ := url.Parse(upstream.URL)
			token := strings.Repeat("x", 40)
			handler, err := NewHandler(target, token)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			req, _ := http.NewRequest("GET", server.URL+"/api/check", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil || string(body) != "fictional" || res.StatusCode != 200 {
				t.Fatal("bad response")
			}
			if got := res.Header.Values("Cache-Control"); len(got) != 1 || got[0] != "no-store" {
				t.Fatalf("bad cache header: %q", got)
			}
			if got := res.Trailer.Values("Cache-Control"); len(got) != 0 {
				t.Fatalf("contradictory cache trailer: %q", got)
			}
			if res.Trailer.Get("X-Synthetic-Trailer") != "ok" {
				t.Fatal("unrelated trailer lost")
			}
		})
	}
}
