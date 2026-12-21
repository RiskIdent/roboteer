package reposilite

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
)

// FakeAPI mimics the quirks of Reposilite's token API:
// PUT overwrites, names must be shorter than 255 characters,
// and GET responds 403 for missing tokens.
type FakeAPI struct {
	tokens   map[string]TokenCreateRequest
	requests int
	// allTaken makes every token name look taken.
	allTaken bool
	// notManager makes the credentials lack the manager permission.
	notManager bool
}

var _ API = (*FakeAPI)(nil)

func newFakeBackend() (*Backend, *FakeAPI) {
	fake := &FakeAPI{tokens: map[string]TokenCreateRequest{}}
	return &Backend{api: fake}, fake
}

func (f *FakeAPI) GetToken(_ context.Context, name string) (TokenDetails, error) {
	f.requests++
	token, ok := f.tokens[name]
	if !ok && !f.allTaken {
		return TokenDetails{}, &APIError{StatusCode: http.StatusForbidden}
	}
	return TokenDetails{Name: name, Description: token.Description}, nil
}

func (f *FakeAPI) ListTokens(context.Context) ([]TokenDetails, error) {
	f.requests++
	var list []TokenDetails
	for name, token := range f.tokens {
		list = append(list, TokenDetails{Name: name, Description: token.Description})
	}
	return list, nil
}

func (f *FakeAPI) PutToken(_ context.Context, name string, request TokenCreateRequest) error {
	f.requests++
	if len(name) >= 255 {
		return &APIError{StatusCode: http.StatusInternalServerError}
	}
	f.tokens[name] = request
	return nil
}

func (f *FakeAPI) DeleteToken(_ context.Context, name string) error {
	f.requests++
	if _, ok := f.tokens[name]; !ok {
		return &APIError{StatusCode: http.StatusNotFound}
	}
	delete(f.tokens, name)
	return nil
}

func (f *FakeAPI) GetAuthMe(context.Context) (AuthMe, error) {
	f.requests++
	if f.notManager {
		return AuthMe{}, nil
	}
	return AuthMe{Permissions: []authMePermission{{Identifier: "access-token:manager"}}}, nil
}

func TestRobotLifecycle(t *testing.T) {
	b, api := newFakeBackend()
	ctx := t.Context()
	expiry := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	metadata := backend.RobotMetadata{Description: "hello", Expiry: expiry, DeleteToken: "dt", ManagedBy: "roboteer v2.0.0"}

	created, err := b.CreateRobot(ctx, backend.RobotCreate{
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
	if created.Secret == "" {
		t.Error("created robot has no secret")
	}
	wantRequest := TokenCreateRequest{
		Type:        "PERSISTENT",
		Secret:      created.Secret,
		Routes:      []route{{"/releases/com/acme/", []string{"r", "w"}}},
		ExpiresAt:   expiry,
		Description: metadata.String(),
	}
	if got := api.tokens[created.ID]; !reflect.DeepEqual(got, wantRequest) {
		t.Errorf("wrong create request\nwant: %#v\ngot:  %#v", wantRequest, got)
	}

	got, err := b.GetRobot(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RobotMetadata != metadata {
		t.Errorf("metadata = %#v, want %#v", got.RobotMetadata, metadata)
	}

	if err := b.DeleteRobot(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.GetRobot(ctx, created.ID); !errors.Is(err, backend.ErrRobotNotFound) {
		t.Errorf("get after delete: got %v, want ErrRobotNotFound", err)
	}
	if err := b.DeleteRobot(ctx, created.ID); !errors.Is(err, backend.ErrRobotNotFound) {
		t.Errorf("delete after delete: got %v, want ErrRobotNotFound", err)
	}
}

func TestInvalidRobotIDIsNotFound(t *testing.T) {
	b, api := newFakeBackend()
	for _, id := range []string{"", "../auth/me", "a:b", strings.Repeat("a", maxNameLen+1)} {
		if _, err := b.GetRobot(t.Context(), id); !errors.Is(err, backend.ErrRobotNotFound) {
			t.Errorf("GetRobot(%q) = %v, want ErrRobotNotFound", id, err)
		}
		if err := b.DeleteRobot(t.Context(), id); !errors.Is(err, backend.ErrRobotNotFound) {
			t.Errorf("DeleteRobot(%q) = %v, want ErrRobotNotFound", id, err)
		}
	}
	if api.requests != 0 {
		t.Errorf("got %d requests, want none", api.requests)
	}
}

func TestCleanupRobots(t *testing.T) {
	b, api := newFakeBackend()
	now := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	describe := func(managedBy string, expiry time.Time) TokenCreateRequest {
		return TokenCreateRequest{Description: backend.RobotMetadata{ManagedBy: managedBy, Expiry: expiry}.String()}
	}
	api.tokens = map[string]TokenCreateRequest{
		"expired":     describe("roboteer v2.0.0", now.Add(-time.Hour)),
		"valid":       describe("roboteer v2.0.0", now.Add(time.Hour)),
		"no-expiry":   describe("roboteer v2.0.0", time.Time{}),
		"not-ours":    describe("someone-else", now.Add(-time.Hour)),
		"admin-token": {Description: "not YAML: ["},
	}

	deleted, err := b.CleanupRobots(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Errorf("deleted %d robots, want 1", deleted)
	}
	if _, ok := api.tokens["expired"]; ok || len(api.tokens) != 4 {
		t.Errorf("want only the expired token deleted, have %d left", len(api.tokens))
	}
}

func TestPingRequiresManager(t *testing.T) {
	b, api := newFakeBackend()
	if err := b.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	api.notManager = true
	if err := b.Ping(t.Context()); err == nil || !strings.Contains(err.Error(), "manager") {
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
	b, api := newFakeBackend()
	api.allTaken = true
	_, err := b.CreateRobot(t.Context(), backend.RobotCreate{NameBase: "foo", Permissions: Permissions{"/": {"r"}}})
	if !errors.Is(err, backend.ErrRobotExists) {
		t.Errorf("got %v, want ErrRobotExists", err)
	}
	if len(api.tokens) != 0 {
		t.Errorf("created %d tokens, want none", len(api.tokens))
	}
}

func TestCreateRobotWithLongName(t *testing.T) {
	b, _ := newFakeBackend()
	created, err := b.CreateRobot(t.Context(), backend.RobotCreate{NameBase: strings.Repeat("a", 300), Permissions: Permissions{"/": {"r"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.ID) != maxNameLen {
		t.Errorf("name is %d chars, want %d", len(created.ID), maxNameLen)
	}
}
