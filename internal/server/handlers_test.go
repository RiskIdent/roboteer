package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/backend/backendtest"
	"github.com/RiskIdent/roboteer/v2/internal/config"
	"github.com/lestrrat-go/jwx/v4/jwt"
)

func TestBuildRobotCreate(t *testing.T) {
	fixedNow := time.Date(2026, 11, 18, 20, 0, 0, 0, time.UTC)
	setTime(t, fixedNow)

	cfg := mustParseConfig(t, `
		function(claims) [
		  'pull:' + claims.repository,
		  if claims.repository == 'other/repo' then 'push:other/repo',
		]
	`)
	token := jwt.New()
	if err := token.Set("repository", "acme/api"); err != nil {
		t.Fatal(err)
	}
	if err := token.Set("sub", "oidc-user"); err != nil {
		t.Fatal(err)
	}

	got, err := buildRobotCreate(robotCreateOptions{
		Config:      cfg,
		Backend:     &backendtest.Fake{},
		Token:       token,
		Subject:     "oidc-user",
		Name:        "requested-name",
		DeleteToken: "delete-token",
		Version:     "v1.2.3",
		RobotTTL:    2 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := backend.RobotCreate{
		NameBase:    "requested-name",
		Permissions: backendtest.Permissions{"pull:acme/api"},
		Expiry:      fixedNow.Add(2 * time.Hour),
		Description: `Robot account for OIDC user "oidc-user"`,
		DeleteToken: "sha256:798a0ba5da468a14f0f9a0269b2f0ee010ff23b764d0e2ddd83381590da87bb0",
		ManagedBy:   "roboteer v1.2.3",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong robot create options\nwant: %#v\ngot:  %#v", want, got)
	}
}

func TestBuildRobotCreateErrors(t *testing.T) {
	token := jwt.New()
	if err := token.Set("repository", "contoso/api"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		config *config.Config
		want   error
	}{
		{
			name:   "no permissions",
			config: mustParseConfig(t, `function(claims) [if claims.repository == 'acme/api' then 'pull']`),
			want:   errNoPermissions,
		},
		{
			name:   "evaluate",
			config: mustParseConfig(t, `function(claims) [claims.missing]`),
			want:   errEvaluateConfig,
		},
		{
			name:   "parse",
			config: mustParseConfig(t, `function(claims) [{ not: 'a string' }]`),
			want:   errEvaluateConfig,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := buildRobotCreate(robotCreateOptions{
				Config:  test.config,
				Backend: &backendtest.Fake{},
				Token:   token,
			})
			if !errors.Is(err, test.want) {
				t.Fatalf("buildRobotCreate() error = %v, want %v", err, test.want)
			}
		})
	}
}

func mustParseConfig(t *testing.T, source string) *config.Config {
	t.Helper()
	cfg, err := config.Parse("test.jsonnet", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func setTime(t *testing.T, value time.Time) {
	t.Helper()
	t.Setenv("__ROBOTEER_TEST_TIME", "set") // this calls t.checkParallel(), to reject calls from parallel tests
	original := now
	now = func() time.Time { return value }
	t.Cleanup(func() { now = original })
}

func TestDeleteRobot(t *testing.T) {
	const deleteToken = "delete-token"
	hash := sha256.Sum256([]byte(deleteToken))

	tests := []struct {
		name        string
		query       string
		wantStatus  int
		wantDeleted bool
	}{
		{name: "existing robot", query: "?robot_id=1", wantStatus: http.StatusNoContent, wantDeleted: true},
		{name: "non-existing robot", query: "?robot_id=13", wantStatus: http.StatusForbidden},
		{name: "missing ID", query: "", wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &backendtest.Fake{}
			robot, err := fake.CreateRobot(t.Context(), backend.RobotCreate{
				DeleteToken: deleteTokenPrefix + hex.EncodeToString(hash[:]),
			})
			if err != nil {
				t.Fatal(err)
			}
			s := newTestServer(t, ServerOptions{Backend: fake})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, apiV1Prefix+"/robot"+test.query, nil)
			req.Header.Set("Authorization", "Bearer "+deleteToken)
			rec := httptest.NewRecorder()
			s.router.ServeHTTP(rec, req)

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d, body: %s", rec.Code, test.wantStatus, rec.Body)
			}
			_, err = fake.GetRobot(t.Context(), robot.ID)
			if deleted := errors.Is(err, backend.ErrRobotNotFound); deleted != test.wantDeleted {
				t.Errorf("deleted = %v, want %v", deleted, test.wantDeleted)
			}
		})
	}
}

func newTestServer(t *testing.T, opt ServerOptions) *Server {
	t.Helper()
	opt.Addr = "127.0.0.1:0"
	opt.Log = slog.New(slog.DiscardHandler)
	s, err := NewServer(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.listener.Close() })
	return s
}
