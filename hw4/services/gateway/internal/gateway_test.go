package gateway_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gateway "github.com/dushparra/kpo-2026/hw4/services/gateway/internal"
)

func TestRoutingPreservesRequestAndResponseContracts(t *testing.T) {
	t.Parallel()
	orders := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			w.WriteHeader(200)
			return
		}
		if r.Header.Get("X-User-ID") != "101" || r.Header.Get("Idempotency-Key") != "key" || r.Header.Get("X-Request-ID") != "request-1" {
			t.Error("lost headers")
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Location", "/orders/created")
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(map[string]string{"path": r.URL.Path, "body": string(body), "method": r.Method})
	}))
	defer orders.Close()
	payments := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("payments")) }))
	defer payments.Close()
	handler, err := gateway.New(orders.URL, payments.URL)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/orders?x=1", strings.NewReader(`{"amount":100}`))
	for key, value := range map[string]string{"X-User-ID": "101", "Idempotency-Key": "key", "X-Request-ID": "request-1", "Content-Type": "application/json"} {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 201 || response.Header().Get("Location") != "/orders/created" || !strings.Contains(response.Body.String(), `\"amount\":100`) {
		t.Fatal(response.Code, response.Body)
	}
	for _, path := range []string{"/accounts", "/accounts/balance", "/accounts/topups"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != "payments" {
			t.Fatal(path, w.Body)
		}
	}
	for _, path := range []string{"/healthz", "/readyz", "/metrics", "/openapi.yaml"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/unknown", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestUpstreamFailureHasReadableErrorAndRequestID(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()
	handler, err := gateway.New(url, url)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/orders", "/accounts/balance", "/readyz"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 503 || w.Header().Get("X-Request-ID") == "" {
			t.Fatal(path, w.Code, w.Body)
		}
	}
}
func TestDeadlineAndUnreadyService(t *testing.T) {
	t.Parallel()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	handler, err := gateway.New(slow.URL, slow.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/orders", nil).WithContext(ctx))
	if w.Code != 504 {
		t.Fatal(w.Code, w.Body)
	}
	unready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer unready.Close()
	handler, err = gateway.New(unready.URL, unready.URL)
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}
func TestInvalidUpstreamConfigurationIsRejected(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "://bad", "ftp://localhost", "http://user:pass@localhost", "http://localhost/path", "http://localhost?x=1", "http://localhost#fragment"} {
		if _, err := gateway.New(raw, "http://localhost"); err == nil {
			t.Fatal("accepted", raw)
		}
		if _, err := gateway.New("http://localhost", raw); err == nil {
			t.Fatal("accepted payments", raw)
		}
	}
}

func TestWebAssetsAreEmbeddedWithoutChangingAPIRouting(t *testing.T) {
	t.Parallel()
	// The frontend must load even when the business services are unavailable.
	handler, err := gateway.New("http://127.0.0.1:1", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, asset := range []struct{ path, contentType, content string }{
		{"/", "text/html", "<title>ВышМаркет"},
		{"/assets/styles.css", "text/css", ".wallet"},
		{"/assets/app.mjs", "text/javascript", "Idempotency-Key"},
	} {
		t.Run(asset.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("GET", asset.path, nil))
			if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), asset.contentType) || !strings.Contains(response.Body.String(), asset.content) {
				t.Fatalf("asset %s: %d %v", asset.path, response.Code, response.Header())
			}
			if response.Header().Get("Content-Security-Policy") == "" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing browser protection headers")
			}
		})
	}
	for _, path := range []string{"/unknown", "/assets/missing.js", "/web/index.html", "/assets/web_test.mjs"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("unexpected frontend fallback for %s: %d", path, response.Code)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "/", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatal("frontend accepts POST", response.Code)
	}
}
