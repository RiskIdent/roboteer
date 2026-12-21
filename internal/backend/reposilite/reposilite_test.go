package reposilite

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
)

// fakeReposilite mimics the quirks of Reposilite's token API:
// PUT overwrites and generates a secret if none is sent,
// names must be shorter than 255 characters, and GET responds 403 for missing tokens.
type fakeReposilite struct {
	mu       sync.Mutex
	tokens   map[string]tokenCreateRequest
	requests int
	// failures is how many of the next requests respond 503.
	failures int
	// allTaken makes every token name look taken.
	allTaken bool
	// notManager makes the credentials lack the manager permission.
	notManager bool
	// failPuts is how many of the next PUTs respond 503 after saving the token.
	failPuts int
	// putSecrets are the secrets sent in every PUT.
	putSecrets []string
}

func newFakeReposilite(t *testing.T) (*fakeReposilite, *Backend) {
	t.Helper()
	os.Clearenv() // Prevent proxy settings from redirecting local test traffic.
	fake := &fakeReposilite{tokens: map[string]tokenCreateRequest{}}
	srv := httptest.NewServer(fake)
	srv.Config.SetKeepAlivesEnabled(false) // idle connections would block synctest from advancing time
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(u, "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	return fake, c
}

func (f *fakeReposilite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	if user, pass, _ := r.BasicAuth(); user != "admin" || pass != "secret" {
		writeError(w, http.StatusUnauthorized, "Invalid authorization credentials")
		return
	}
	if f.failures > 0 {
		f.failures--
		writeError(w, http.StatusServiceUnavailable, "")
		return
	}

	name, isToken := strings.CutPrefix(r.URL.Path, "/api/tokens/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
		perms := []map[string]string{}
		if !f.notManager {
			perms = append(perms, map[string]string{"identifier": "access-token:manager", "shortcut": "m"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"permissions": perms})
	case r.Method == http.MethodGet && r.URL.Path == "/api/tokens":
		list := []tokenDetails{}
		for name, token := range f.tokens {
			list = append(list, tokenDetails{Name: name, Description: token.Description})
		}
		_ = json.NewEncoder(w).Encode(list)
	case !isToken:
		writeError(w, http.StatusNotFound, "Not found")
	case r.Method == http.MethodGet:
		token, ok := f.tokens[name]
		if !ok && !f.allTaken {
			writeError(w, http.StatusForbidden, "You must be the token owner or a manager to access this.")
			return
		}
		_ = json.NewEncoder(w).Encode(tokenDetails{Name: name, Description: token.Description})
	case r.Method == http.MethodPut:
		var req tokenCreateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(name) >= 255 {
			writeError(w, http.StatusInternalServerError, "")
			return
		}
		f.putSecrets = append(f.putSecrets, req.Secret)
		if req.Secret == "" {
			req.Secret = rand.Text()
		}
		f.tokens[name] = req
		if f.failPuts > 0 {
			f.failPuts--
			writeError(w, http.StatusServiceUnavailable, "")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"secret": req.Secret})
	case r.Method == http.MethodDelete:
		if _, ok := f.tokens[name]; !ok {
			writeError(w, http.StatusNotFound, "Token not found")
			return
		}
		delete(f.tokens, name)
	default:
		writeError(w, http.StatusMethodNotAllowed, "")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "message": message})
}

func TestRobotLifecycle(t *testing.T) {
	fake, c := newFakeReposilite(t)
	ctx := t.Context()
	expiry := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	metadata := backend.RobotMetadata{Description: "hello", Expiry: expiry, DeleteToken: "dt", ManagedBy: "roboteer v2.0.0"}

	created, err := c.CreateRobot(ctx, backend.RobotCreate{
		NameBase:      "repo:acme/foo:ref:refs/heads/main",
		RobotMetadata: metadata,
		Permissions:   Permissions{"/releases/com/acme/": {"r", "w"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.ID, "repo-acme-foo-ref-refs-heads-main-") || created.Name != created.ID {
		t.Errorf("unexpected ID %q and name %q", created.ID, created.Name)
	}
	wantRequest := tokenCreateRequest{
		Type:        "PERSISTENT",
		Secret:      created.Secret,
		Routes:      []route{{"/releases/com/acme/", []string{"r", "w"}}},
		ExpiresAt:   expiry,
		Description: metadata.String(),
	}
	if got := fake.tokens[created.ID]; !reflect.DeepEqual(got, wantRequest) {
		t.Errorf("wrong create request\nwant: %#v\ngot:  %#v", wantRequest, got)
	}

	got, err := c.GetRobot(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RobotMetadata != metadata {
		t.Errorf("metadata = %#v, want %#v", got.RobotMetadata, metadata)
	}

	if err := c.DeleteRobot(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetRobot(ctx, created.ID); !errors.Is(err, backend.ErrRobotNotFound) {
		t.Errorf("get after delete: got %v, want ErrRobotNotFound", err)
	}
	if err := c.DeleteRobot(ctx, created.ID); !errors.Is(err, backend.ErrRobotNotFound) {
		t.Errorf("delete after delete: got %v, want ErrRobotNotFound", err)
	}
}

func TestInvalidRobotIDIsNotFound(t *testing.T) {
	fake, c := newFakeReposilite(t)
	for _, id := range []string{"", "../auth/me", "a:b", strings.Repeat("a", maxNameLen+1)} {
		if _, err := c.GetRobot(t.Context(), id); !errors.Is(err, backend.ErrRobotNotFound) {
			t.Errorf("GetRobot(%q) = %v, want ErrRobotNotFound", id, err)
		}
		if err := c.DeleteRobot(t.Context(), id); !errors.Is(err, backend.ErrRobotNotFound) {
			t.Errorf("DeleteRobot(%q) = %v, want ErrRobotNotFound", id, err)
		}
	}
	if fake.requests != 0 {
		t.Errorf("got %d requests, want none", fake.requests)
	}
}

func TestCleanupRobots(t *testing.T) {
	fake, c := newFakeReposilite(t)
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	describe := func(managedBy string, expiry time.Time) tokenCreateRequest {
		return tokenCreateRequest{Description: backend.RobotMetadata{ManagedBy: managedBy, Expiry: expiry}.String()}
	}
	fake.tokens = map[string]tokenCreateRequest{
		"expired":     describe("roboteer v2.0.0", now.Add(-time.Hour)),
		"valid":       describe("roboteer v2.0.0", now.Add(time.Hour)),
		"no-expiry":   describe("roboteer v2.0.0", time.Time{}),
		"not-ours":    describe("someone-else", now.Add(-time.Hour)),
		"admin-token": {Description: "not YAML: ["},
	}

	deleted, err := c.CleanupRobots(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Errorf("deleted %d robots, want 1", deleted)
	}
	if _, ok := fake.tokens["expired"]; ok || len(fake.tokens) != 4 {
		t.Errorf("want only the expired token deleted, have %d left", len(fake.tokens))
	}
}

func TestRetriesTransientErrors(t *testing.T) {
	fake, c := newFakeReposilite(t)
	fake.failures = 2
	synctest.Test(t, func(t *testing.T) {
		if err := c.Ping(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
	if fake.requests != 3 {
		t.Errorf("got %d requests, want 3", fake.requests)
	}
}

func TestPingFailsOnBadCredentials(t *testing.T) {
	fake, c := newFakeReposilite(t)
	c.password = "wrong"
	err := c.Ping(t.Context())
	if !hasStatus(err, http.StatusUnauthorized) || !strings.Contains(err.Error(), "Invalid authorization credentials") {
		t.Errorf("got %v, want 401 with Reposilite's message", err)
	}

	c.password = "secret"
	fake.notManager = true
	if err := c.Ping(t.Context()); err == nil || !strings.Contains(err.Error(), "manager") {
		t.Errorf("got %v, want error about the missing manager permission", err)
	}
}

func TestNormalizeRobotName(t *testing.T) {
	const suffix = "abcd1234"
	tests := []struct{ base, want string }{
		{"repo:acme/foo:environment:maven", "repo-acme-foo-environment-maven-" + suffix},
		{":::", suffix},
		{strings.Repeat("a", 300), strings.Repeat("a", maxNameLen-len(suffix)-1) + "-" + suffix},
	}
	for _, tt := range tests {
		got := normalizeRobotName(tt.base, suffix)
		if got != tt.want {
			t.Errorf("normalizeRobotName(%q) = %q, want %q", tt.base, got, tt.want)
		}
		if !isValidName(got) {
			t.Errorf("normalizeRobotName(%q) = %q, which isValidName rejects", tt.base, got)
		}
	}
}

func TestCreateRobotDoesNotOverwrite(t *testing.T) {
	fake, c := newFakeReposilite(t)
	fake.allTaken = true
	_, err := c.CreateRobot(t.Context(), backend.RobotCreate{NameBase: "foo", Permissions: Permissions{"/": {"r"}}})
	if !errors.Is(err, backend.ErrRobotExists) {
		t.Errorf("got %v, want ErrRobotExists", err)
	}
	if len(fake.tokens) != 0 {
		t.Errorf("created %d tokens, want none", len(fake.tokens))
	}
}

func TestCreateRobotRetrySendsSameSecret(t *testing.T) {
	fake, c := newFakeReposilite(t)
	fake.failPuts = 1
	var created backend.Robot
	synctest.Test(t, func(t *testing.T) {
		var err error
		created, err = c.CreateRobot(t.Context(), backend.RobotCreate{NameBase: "foo", Permissions: Permissions{"/": {"r"}}})
		if err != nil {
			t.Fatal(err)
		}
	})
	if len(fake.putSecrets) != 2 || created.Secret == "" ||
		fake.putSecrets[0] != created.Secret || fake.putSecrets[1] != created.Secret {
		t.Errorf("PUT secrets = %q, want 2 times the returned %q", fake.putSecrets, created.Secret)
	}
}

func TestCreateRobotWithLongName(t *testing.T) {
	_, c := newFakeReposilite(t)
	created, err := c.CreateRobot(t.Context(), backend.RobotCreate{NameBase: strings.Repeat("a", 300), Permissions: Permissions{"/": {"r"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.ID) != maxNameLen {
		t.Errorf("name is %d chars, want %d", len(created.ID), maxNameLen)
	}
}
