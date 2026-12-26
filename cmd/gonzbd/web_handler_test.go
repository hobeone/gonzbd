package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hobeone/gonzbd/internal/config"
)

func TestNewWebHandler_UsesConfiguredTrustForSecureCookie(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		General: config.GeneralConfig{
			LocalRanges: []string{"10.0.0.0/8"},
		},
	}
	h, err := newWebHandler(cfg, func() string { return "test-session-key" }, func(*http.Request) bool { return true })
	if err != nil {
		t.Fatalf("newWebHandler: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://10.0.0.5/", nil)
	req.RemoteAddr = "10.0.0.5:12345"
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	cookies := rr.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie to be set")
	}
	if !cookies[0].Secure {
		t.Fatalf("session cookie Secure = false for trusted local_ranges peer with X-Forwarded-Proto: https; want true")
	}
}
