package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBearerSchemeAllowsMultipleSpaces(t *testing.T) {
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstreamServer.Close()
	upstream, err := url.Parse(upstreamServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("v", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, header string
		want         int
	}{
		{"single ASCII space", "Bearer " + token, http.StatusNoContent},
		{"multiple ASCII spaces", "Bearer  " + token, http.StatusNoContent},
		{"case insensitive and spaces", "bearer    " + token, http.StatusNoContent},
		{"trailing token space", "Bearer " + token + " ", http.StatusUnauthorized},
		{"tab separator", "Bearer\t" + token, http.StatusUnauthorized},
		{"tab after ASCII spaces", "Bearer  \t" + token, http.StatusUnauthorized},
		{"nonbreaking space separator", "Bearer\u00a0" + token, http.StatusUnauthorized},
		{"wrong token despite spaces", "Bearer  " + token + "x", http.StatusUnauthorized},
		{"no credential", "Bearer    ", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
			request.Header.Set("Authorization", tc.header)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Errorf("got %d, want %d", response.Code, tc.want)
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Error("protected response should not be cached")
			}
		})
	}
}
