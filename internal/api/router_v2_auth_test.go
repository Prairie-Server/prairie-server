package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/prairie-server/prairie-server/internal/apiv2"
	"github.com/prairie-server/prairie-server/internal/clientip"
	"github.com/prairie-server/prairie-server/internal/config"
	evt "github.com/prairie-server/prairie-server/internal/events"
	"github.com/prairie-server/prairie-server/internal/playback"
	"github.com/prairie-server/prairie-server/internal/secret"
	"github.com/prairie-server/prairie-server/internal/userstore/pgstore"
)

// unreachableDBDependencies has the real repositories configured against an
// unavailable database, so every lookup fails without requiring one. Request
// rate limiting is off.
func unreachableDBDependencies(t *testing.T) Dependencies {
	t.Helper()
	cfg, err := config.LoadFromDB(map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(t.Context(), "postgres://nobody:nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	cipher, err := secret.New(bytes.Repeat([]byte{0}, secret.MinMasterKeyLen))
	if err != nil {
		t.Fatal(err)
	}
	return Dependencies{
		Config:           cfg,
		AppContext:       t.Context(),
		DB:               pool,
		SecretCipher:     cipher,
		ClientIPResolver: clientip.NewResolver(nil),
		NodeID:           "auth-envelope-test",
		PublicURL:        "https://prairie.example.test",
	}
}

// newUnreachableDBServer serves the complete listener with
// unreachableDBDependencies.
func newUnreachableDBServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(NewRouter(unreachableDBDependencies(t)))
	t.Cleanup(server.Close)
	return server
}

// TestRouterBuildsWithTheLiveControlRoute builds the router with every live
// TV part, as a server does. The peer control route is then registered on the
// root router, and chi panics on any root middleware mounted after a route:
// the stream-token mount once was, and the server could not start. The other
// tests that build this router skip without PRAIRIE_TEST_DATABASE_URL.
func TestRouterBuildsWithTheLiveControlRoute(t *testing.T) {
	deps := unreachableDBDependencies(t)
	deps.Config.Auth.JWTSecret = "test-signing-secret"
	deps.AppContext = nil // The live parts are built and never started.
	deps.UserStoreProvider = pgstore.NewPostgresProvider(deps.DB)
	deps.SessionMgr = playback.NewSessionManager(0, 0)
	deps.EventsHub = evt.NewHub("test", nil)

	router := newChiRouter(deps)
	if !router.Match(chi.NewRouteContext(), http.MethodPost, liveControlPath) {
		t.Fatal("the live control route is not mounted, so this test no longer covers its order with root middleware")
	}
}

// TestRouterAuthDenialEnvelopes checks the shared auth middleware through
// the complete listener, including the outer middleware and v2 delegation.
func TestRouterAuthDenialEnvelopes(t *testing.T) {
	// The API-key lookup fails on the unavailable database. A lookup that
	// fails judges nothing about the key, so it is a retryable 503, not a 401.
	server := newUnreachableDBServer(t)

	for _, tc := range []struct {
		name    string
		header  string
		problem apiv2.ProblemType
	}{
		{"missing credential", "", apiv2.TypeAuthenticationRequired},
		{"malformed header", "Basic invalid", apiv2.TypeAuthenticationRequired},
		{"invalid JWT", "Bearer invalid", apiv2.TypeInvalidToken},
		{"failed API key lookup", "Bearer sa_missing", apiv2.TypeDependencyUnavailable},
	} {
		{
			const path = "/api/v2/account/me"
			t.Run(tc.name, func(t *testing.T) {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", tc.header)
				req.Header.Set("X-Request-ID", "client-selected")
				response, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = response.Body.Close() }()
				body, err := io.ReadAll(response.Body)
				if err != nil {
					t.Fatal(err)
				}
				if response.StatusCode != tc.problem.Status {
					t.Fatalf("status = %d, body = %s", response.StatusCode, body)
				}
				if tc.problem.Status == http.StatusServiceUnavailable && response.Header.Get("Retry-After") == "" {
					t.Fatalf("503 without Retry-After: headers = %v", response.Header)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(body, &fields); err != nil {
					t.Fatalf("invalid JSON: %v: %s", err, body)
				}
				var problem apiv2.Problem
				if err := json.Unmarshal(body, &problem); err != nil {
					t.Fatal(err)
				}
				requestID := response.Header.Get(apiv2.RequestIDHeader)
				if response.Header.Get("Content-Type") != "application/problem+json" || response.Header.Get("Cache-Control") != "no-store" {
					t.Fatalf("problem headers = %v", response.Header)
				}
				if len(fields) != 5 || problem.Type != tc.problem.URI() || problem.Title != tc.problem.Title || problem.Status != response.StatusCode || problem.Detail == "" {
					t.Fatalf("invalid problem envelope: %s", body)
				}
				if requestID == "" || requestID == "client-selected" || problem.Instance != "urn:silo:request:"+requestID {
					t.Fatalf("request ID = %q, problem instance = %q", requestID, problem.Instance)
				}
			})
		}
	}
}

// Password sign-in spends one attempt budget per sign-in name, with request
// rate limiting off, so once a name has used its ten
// attempts the next is refused with 429 and Retry-After, while other names
// keep their own budget. The attempts here fail on the unavailable database;
// they count all the same.
func TestRouterLimitsSignInAttemptsPerName(t *testing.T) {
	server := newUnreachableDBServer(t)
	signIn := func(path, name string) (status int, retryAfter string) {
		t.Helper()
		body := `{"username":"` + name + `","password":"guess"}`
		response, err := server.Client().Post(server.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		return response.StatusCode, response.Header.Get("Retry-After")
	}

	const budget = 10 // ratelimit.SignInNamePolicy
	const login = "/api/v2/auth/login"
	for i := range budget {
		if status, _ := signIn(login, "alice"); status == http.StatusTooManyRequests {
			t.Fatalf("attempt %d refused, want %d attempts allowed", i+1, budget)
		}
	}
	if status, retryAfter := signIn(login, "alice"); status != http.StatusTooManyRequests || retryAfter == "" {
		t.Fatalf("after the budget: status = %d, Retry-After = %q; want 429 with Retry-After", status, retryAfter)
	}
	if status, _ := signIn(login, "bob"); status == http.StatusTooManyRequests {
		t.Fatal("another name was refused")
	}
}
