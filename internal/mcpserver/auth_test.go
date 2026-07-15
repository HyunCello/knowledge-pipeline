package mcpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAuthMiddleware_LocalhostBypass verifies that requests from 127.0.0.1
// bypass token authentication entirely.
func TestAuthMiddleware_LocalhostBypass(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if !called {
		t.Error("localhost request should bypass auth and reach handler")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

// TestAuthMiddleware_RemoteWithValidToken verifies that remote requests
// with a correct Bearer token are allowed through.
func TestAuthMiddleware_RemoteWithValidToken(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "192.168.1.100:54321"
	req.Header.Set("Authorization", "Bearer secret123")
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if !called {
		t.Error("remote request with valid token should reach handler")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

// TestAuthMiddleware_RemoteWithoutToken verifies that remote requests
// without an Authorization header are rejected with 401.
func TestAuthMiddleware_RemoteWithoutToken(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "10.0.0.5:54321"
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if called {
		t.Error("remote request without token should NOT reach handler")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}
}

// TestAuthMiddleware_RemoteWithWrongToken verifies that remote requests
// with an incorrect token are rejected with 401.
func TestAuthMiddleware_RemoteWithWrongToken(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "10.0.0.5:54321"
	req.Header.Set("Authorization", "Bearer wrongtoken")
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if called {
		t.Error("remote request with wrong token should NOT reach handler")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}
}

// TestAuthMiddleware_RemoteWithBadFormat verifies that a malformed
// Authorization header (not "Bearer <token>") is rejected.
func TestAuthMiddleware_RemoteWithBadFormat(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "10.0.0.5:54321"
	req.Header.Set("Authorization", "Basic secret123")
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if called {
		t.Error("remote request with non-Bearer auth should NOT reach handler")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}
}

// TestAuthMiddleware_IPv6Localhost verifies that ::1 is treated as localhost.
func TestAuthMiddleware_IPv6Localhost(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	mw := authMiddleware("secret123", next)

	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "[::1]:54321"
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, req)

	if !called {
		t.Error("IPv6 localhost should bypass auth")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

// TestIsLocalhost covers the localhost detection helper.
func TestIsLocalhost(t *testing.T) {
	tests := []struct {
		name   string
		addr   string
		headers map[string]string
		expect bool
	}{
		{"direct localhost", "127.0.0.1:12345", nil, true},
		{"direct IPv6 localhost", "[::1]:54321", nil, true},
		{"direct localhost name", "localhost:8080", nil, true},
		{"direct remote", "192.168.1.1:80", nil, false},
		{"CF tunnel (has CF-Connecting-IP)", "127.0.0.1:12345", map[string]string{"CF-Connecting-IP": "203.0.113.50"}, false},
		{"proxy (has X-Forwarded-For)", "127.0.0.1:12345", map[string]string{"X-Forwarded-For": "203.0.113.50"}, false},
		{"remote with no proxy headers", "10.0.0.5:443", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &http.Request{RemoteAddr: tt.addr, Header: http.Header{}}
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			if got := isLocalhost(req); got != tt.expect {
				t.Errorf("isLocalhost() = %v, want %v", got, tt.expect)
			}
		})
	}
}
