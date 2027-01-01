package gateway
import (
    "fmt"
    "io"
    "net/http"
    "net/http/httptest"
    "net/url"
    "strings"
    "testing"
    "time"
)
func TestAuthorizedProxyAndHeaderIsolation(t *testing.T) {
    target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if r.Header.Get("Authorization") != "" { t.Error("gateway secret leaked upstream") }
        if r.Header.Get("Cookie") != "" { t.Error("cookie leaked upstream") }
        w.WriteHeader(204)
    })); defer target.Close()
    u,_ := url.Parse(target.URL)
    token := strings.Repeat("a", 40)
    h,err := NewHandler(u,token); if err!=nil {t.Fatal(err)}
    unauth:=httptest.NewRecorder(); h.ServeHTTP(unauth,httptest.NewRequest("GET","/api/jobs",nil))
    if unauth.Code!=401 {t.Fatalf("expected 401; got %d",unauth.Code)}
    req:=httptest.NewRequest("GET","/api/jobs",nil); req.Header.Set("Authorization","Bearer "+token);req.Header.Set("Cookie","session=secret")
    ok:=httptest.NewRecorder(); h.ServeHTTP(ok,req)
    if ok.Code!=204 {t.Fatalf("expected 204; got %d",ok.Code)}
}
func TestRejectsUnsafeSettings(t *testing.T) {
    u,_:=url.Parse("https://example.com")
    if _,err:=NewHandler(u,strings.Repeat("x",40));err==nil {t.Fatal("public upstream must be rejected")}
    u,_=url.Parse("http://127.0.0.1:9000")
    if _,err:=NewHandler(u,"weak");err==nil {t.Fatal("weak tokens rejected")}
}

func TestRejectsOversizedRequestBody(t *testing.T) {
    target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
        w.WriteHeader(http.StatusNoContent)
    }))
    defer target.Close()
    upstream, err := url.Parse(target.URL)
    if err != nil {
        t.Fatal(err)
    }
    token := strings.Repeat("a", 40)
    handler, err := NewHandler(upstream, token)
    if err != nil {
        t.Fatal(err)
    }
    request := httptest.NewRequest(http.MethodPost, "/api/upload",
        strings.NewReader(strings.Repeat("x", int(maxRequestBodyBytes+1))))
    request.Header.Set("Authorization", "Bearer "+token)
    response := httptest.NewRecorder()
    handler.ServeHTTP(response, request)
    if response.Code != http.StatusRequestEntityTooLarge {
        t.Fatalf("expected 413, got %d", response.Code)
    }
}

func TestRequiresBearerScheme(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	upstream, err := url.Parse(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, header string
		want         int
	}{
		{"raw token", token, http.StatusUnauthorized},
		{"different scheme", "Basic " + token, http.StatusUnauthorized},
		{"empty bearer token", "Bearer ", http.StatusUnauthorized},
		{"case insensitive scheme", "bearer " + token, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
			request.Header.Set("Authorization", tc.header)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.want {
				t.Errorf("expected status %d, got %d", tc.want, response.Code)
			}
		})
	}
}

func TestProxyIgnoresSpoofedForwardingHeaders(t *testing.T) {
    upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
        if got := req.Header.Get("Authorization"); got != "" {
            t.Errorf("secret leaked to upstream: %q", got)
        }
        if got := req.Header.Get("Cookie"); got != "" {
            t.Errorf("cookie leaked to upstream: %q", got)
        }
        if got := req.Header.Get("Forwarded"); got != "" {
            t.Errorf("untrusted Forwarded leaked: %q", got)
        }
        if got := req.Header.Get("X-Real-IP"); got != "" {
            t.Errorf("untrusted X-Real-IP leaked: %q", got)
        }
        if got := req.Header.Get("X-Forwarded-User"); got != "" {
            t.Errorf("untrusted identity header leaked: %q", got)
        }
        if got := req.Header.Get("X-Forwarded-Prefix"); got != "" {
            t.Errorf("untrusted routing header leaked: %q", got)
        }
        if got := req.Header.Get("X-Forwarded-For"); got != "192.0.2.1" {
            t.Errorf("forwarded client IP should be the socket peer, got %q", got)
        }
        if got := req.Header.Get("X-Forwarded-Host"); got != "gateway.example" {
            t.Errorf("expected true incoming Host, got %q", got)
        }
        if got := req.Header.Get("X-Forwarded-Proto"); got != "http" {
            t.Errorf("expected true scheme, got %q", got)
        }
        if req.URL.Path != "/api/jobs" || req.URL.RawQuery != "limit=3" {
            t.Errorf("unexpected proxied URL %s", req.URL.String())
        }
        w.WriteHeader(http.StatusNoContent)
    }))
    defer upstreamServer.Close()
    upstream, err := url.Parse(upstreamServer.URL)
    if err != nil { t.Fatal(err) }
    token := strings.Repeat("b", 40)
    gateway, err := NewHandler(upstream, token)
    if err != nil { t.Fatal(err) }
    request := httptest.NewRequest(http.MethodGet, "http://gateway.example/api/jobs?limit=3", nil)
    request.RemoteAddr = "192.0.2.1:1234"
    request.Header.Set("Authorization", "Bearer "+token)
    request.Header.Set("Cookie", "session=secret")
    request.Header.Set("Forwarded", "for=203.0.113.10;proto=https")
    request.Header.Set("X-Real-IP", "203.0.113.10")
    request.Header.Set("X-Forwarded-For", "203.0.113.10")
    request.Header.Set("X-Forwarded-Host", "attacker.example")
    request.Header.Set("X-Forwarded-Proto", "https")
    request.Header.Set("X-Forwarded-User", "admin")
    request.Header.Set("X-Forwarded-Prefix", "/admin")
    response := httptest.NewRecorder()
    gateway.ServeHTTP(response, request)
    if response.Code != http.StatusNoContent {
        t.Fatalf("expected 204, got %d: %s", response.Code, response.Body.String())
    }
}

func TestRejectsDuplicateAuthorizationHeaders(t *testing.T) {
    target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        t.Error("ambiguous Authorization headers must not reach upstream")
        w.WriteHeader(http.StatusNoContent)
    }))
    defer target.Close()
    upstream, err := url.Parse(target.URL)
    if err != nil { t.Fatal(err) }
    token := strings.Repeat("a", 40)
    handler, err := NewHandler(upstream, token)
    if err != nil { t.Fatal(err) }

    for _, headers := range [][]string{
        {"Bearer " + token, "Bearer " + token},
        {"Bearer " + token, "Basic attacker"},
        {"Basic attacker", "Bearer " + token},
    } {
        request := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
        for _, header := range headers {
            request.Header.Add("Authorization", header)
        }
        response := httptest.NewRecorder()
        handler.ServeHTTP(response, request)
        if response.Code != http.StatusUnauthorized {
            t.Errorf("expected 401 for %v, got %d", headers, response.Code)
        }
    }
}

func TestLimiterBoundsDistinctClientBuckets(t *testing.T) {
    now := time.Now()
    buckets := make(map[string]window, maxRateLimitBuckets)
    for i := 0; i < maxRateLimitBuckets; i++ {
        buckets[fmt.Sprintf("client-%d", i)] = window{since: now, count: 1}
    }
    limiter := &limiter{buckets: buckets, lastCleanup: now}

    if limiter.allow("new-client") {
        t.Fatal("new client must be rejected when the bucket map is at capacity")
    }
    if got := len(limiter.buckets); got != maxRateLimitBuckets {
        t.Fatalf("bucket map grew beyond its configured limit: got %d", got)
    }
}

func TestLimiterReusesExpiredBucketAtCapacity(t *testing.T) {
    now := time.Now()
    buckets := make(map[string]window, maxRateLimitBuckets)
    for i := 0; i < maxRateLimitBuckets; i++ {
        buckets[fmt.Sprintf("client-%d", i)] = window{since: now, count: 1}
    }
    buckets["client-0"] = window{since: now.Add(-rateLimitWindow), count: 60}
    limiter := &limiter{buckets: buckets, lastCleanup: now}

    if !limiter.allow("client-0") {
        t.Fatal("an expired client bucket should be reusable at capacity")
    }
    if got := limiter.buckets["client-0"].count; got != 1 {
        t.Fatalf("expired bucket should start a fresh window with count 1, got %d", got)
    }
    if got := len(limiter.buckets); got != maxRateLimitBuckets {
        t.Fatalf("reusing an expired bucket should not change map size, got %d", got)
    }
}

func TestLimiterReclaimsExpiredBucketsDuringCleanup(t *testing.T) {
    now := time.Now()
    limiter := &limiter{
        buckets: map[string]window{
            "expired-client": {since: now.Add(-rateLimitWindow), count: 60},
        },
        lastCleanup: now.Add(-rateLimitCleanupInterval),
    }

    if !limiter.allow("new-client") {
        t.Fatal("new client should be accepted after expired buckets are reclaimed")
    }
    if _, exists := limiter.buckets["expired-client"]; exists {
        t.Fatal("expired bucket should be removed during cleanup")
    }
}

func TestProxyDoesNotForwardProxyAuthorization(t *testing.T) {
    target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if got := r.Header.Get("Proxy-Authorization"); got != "" {
            t.Errorf("client proxy credentials reached upstream: %q", got)
        }
        w.WriteHeader(http.StatusNoContent)
    }))
    defer target.Close()
    upstream, err := url.Parse(target.URL)
    if err != nil { t.Fatal(err) }
    token := strings.Repeat("p", 40)
    handler, err := NewHandler(upstream, token)
    if err != nil { t.Fatal(err) }
    req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
    req.Header.Set("Authorization", "Bearer "+token)
    req.Header.Set("Proxy-Authorization", "Basic client-proxy-credential")
    response := httptest.NewRecorder()
    handler.ServeHTTP(response, req)
    if response.Code != http.StatusNoContent {
        t.Fatalf("expected 204, got %d: %s", response.Code, response.Body.String())
    }
}

func TestGatewayTokenRejectsControlCharactersAndExcessiveLength(t *testing.T) {
    upstream, _ := url.Parse("http://127.0.0.1:9000")
    for _, token := range []string{
        strings.Repeat("a", 31), strings.Repeat("a", 4097),
        " " + strings.Repeat("a", 40), strings.Repeat("a", 40) + "\n",
    } {
        if _, err := NewHandler(upstream, token); err == nil {
            t.Fatalf("invalid secret length=%d accepted", len(token))
        }
    }
    if _, err := NewHandler(upstream, strings.Repeat("z", 32)); err != nil {
        t.Fatalf("valid minimum token rejected: %v", err)
    }
}

func TestUnknownLengthOversizedBodyDoesNotReachUpstream(t *testing.T) {
    reached := false
    target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
        reached = true
        w.WriteHeader(http.StatusNoContent)
    }))
    defer target.Close()
    upstream, _ := url.Parse(target.URL)
    token := strings.Repeat("q", 40)
    handler, err := NewHandler(upstream, token)
    if err != nil { t.Fatal(err) }
    request := httptest.NewRequest(http.MethodPost, "/api/upload",
        strings.NewReader(strings.Repeat("x", int(maxRequestBodyBytes)+1)))
    request.ContentLength = -1
    request.Header.Set("Authorization", "Bearer "+token)
    response := httptest.NewRecorder()
    handler.ServeHTTP(response, request)
    if response.Code != http.StatusRequestEntityTooLarge || reached {
        t.Fatalf("expected 413 before proxy: code=%d reached=%v", response.Code, reached)
    }
}

type observedBody struct{ read bool }

func (body *observedBody) Read(_ []byte) (int, error) {
	body.read = true
	return 0, io.EOF
}

func (*observedBody) Close() error { return nil }

func TestLimitsRequestsBeforeReadingBody(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	upstream, _ := url.Parse(target.URL)
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 60; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Fatalf("request %d returned %d", i, response.Code)
		}
	}
	body := &observedBody{}
	req := httptest.NewRequest(http.MethodPost, "/api/jobs", body)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusTooManyRequests || body.read {
		t.Fatalf("expected 429 and an unread body, got status %d, read %t", response.Code, body.read)
	}
}

func TestRejectsNonCanonicalRoutes(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("noncanonical path reached the upstream")
	}))
	defer target.Close()
	upstream, _ := url.Parse(target.URL)
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/../health", "/api/jobs//list", "/api/jobs%2Flist", "/api/jobs%5Clist", "/api/jobs%00", "/api/jobs%0A", "/api/jobs%7F", "/api/jobs%C2%85", "/api/jobs%FF"} {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d", route, response.Code)
		}
	}
}

func TestValidatedUpstreamCannotBeChangedByCaller(t *testing.T) {
	original := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer original.Close()
	changed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("mutated URL redirected a validated gateway")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer changed.Close()
	u, err := url.Parse(original.URL)
	if err != nil {
		t.Fatal(err)
	}
	next, err := url.Parse(changed.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 40)
	h, err := NewHandler(u, token)
	if err != nil {
		t.Fatal(err)
	}
	*u = *next
	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", res.Code)
	}
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	if unauth.Code != http.StatusUnauthorized || unauth.Header().Get("WWW-Authenticate") != `Bearer realm="api"` {
		t.Fatal("missing authentication challenge")
	}
}

func TestValidUnicodeRoutePreserved(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/café/" || r.URL.RawQuery != "limit=3" {
			t.Errorf("valid route changed: %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	upstream, _ := url.Parse(target.URL)
	token := strings.Repeat("a", 40)
	handler, err := NewHandler(upstream, token)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/caf%C3%A9/?limit=3", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid unicode route returned %d", response.Code)
	}
}
