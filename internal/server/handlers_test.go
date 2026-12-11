package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/config"
	"github.com/RiskIdent/roboteer/v2/internal/harbor"
	"github.com/lestrrat-go/jwx/v4/jwt"
)

func TestBuildRobotCreate(t *testing.T) {
	fixedNow := time.Date(2026, 11, 18, 20, 0, 0, 0, time.UTC)
	setTime(t, fixedNow)

	cfg := mustParseConfig(t, `
		local lib = {
		  project(name, access):: { kind: 'project', namespace: name, access: access },
		  allProjects(access):: self.project('*', access),
		  system(access):: { kind: 'system', access: access },
		};
		function(claims) [
		  lib.project(std.split(claims.repository, '/')[1], { resource: ['project-action'] }),
		  lib.project(std.split(claims.repository, '/')[1], { resource: ['role-action', 'project-action'] }),
		  lib.allProjects({ resource: ['all-project-action'] }),
		  lib.system({ resource: ['system-action'] }),
		  if claims.repository == 'other/repo' then lib.system({ resource: ['other-action'] }),
		]
	`)
	token := jwt.New()
	if err := token.Set("repository", "acme/api"); err != nil {
		t.Fatal(err)
	}
	if err := token.Set("sub", "oidc-user"); err != nil {
		t.Fatal(err)
	}

	got, _, err := buildRobotCreate(robotCreateOptions{
		Config:      cfg,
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
	want := harbor.RobotCreate{
		NameBase: "requested-name",
		ProjectPermissions: map[string]harbor.Permissions{
			"api": {"resource": {"project-action", "role-action"}},
		},
		AllProjectPermissions: harbor.Permissions{"resource": {"all-project-action"}},
		SystemPermissions:     harbor.Permissions{"resource": {"system-action"}},
		Expiry:                fixedNow.Add(2 * time.Hour),
		Description:           `Robot account for OIDC user "oidc-user"`,
		DeleteToken:           "sha256:798a0ba5da468a14f0f9a0269b2f0ee010ff23b764d0e2ddd83381590da87bb0",
		ManagedBy:             "roboteer v1.2.3",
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
			config: mustParseConfig(t, `function(claims) [if claims.repository == 'acme/api' then {}]`),
			want:   errNoPermissions,
		},
		{
			name:   "evaluate",
			config: mustParseConfig(t, `function(claims) [{ kind: 'unknown', access: { resource: ['action'] } }]`),
			want:   errEvaluateConfig,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := buildRobotCreate(robotCreateOptions{
				Config: test.config,
				Token:  token,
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
	robot := harbor.Robot{
		ID:          42,
		DeleteToken: deleteTokenPrefix + hex.EncodeToString(hash[:]),
	}

	tests := []struct {
		name        string
		query       string
		wantStatus  int
		wantDeleted []int64
	}{
		{name: "existing robot", query: "?robot_id=42", wantStatus: http.StatusNoContent, wantDeleted: []int64{42}},
		{name: "non-existing robot", query: "?robot_id=13", wantStatus: http.StatusForbidden},
		{name: "non-numeric ID", query: "?robot_id=abc", wantStatus: http.StatusForbidden},
		{name: "missing ID", query: "", wantStatus: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hc := &fakeHarbor{robots: map[int64]harbor.Robot{robot.ID: robot}}
			s := newTestServer(t, ServerOptions{Harbor: hc})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, apiV1Prefix+"/robot"+test.query, nil)
			req.Header.Set("Authorization", "Bearer "+deleteToken)
			rec := httptest.NewRecorder()
			s.router.ServeHTTP(rec, req)

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d, body: %s", rec.Code, test.wantStatus, rec.Body)
			}
			if !reflect.DeepEqual(hc.deleted, test.wantDeleted) {
				t.Errorf("deleted = %v, want %v", hc.deleted, test.wantDeleted)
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

type fakeHarbor struct {
	createdID int64
	robots    map[int64]harbor.Robot
	deleted   []int64
}

func (f *fakeHarbor) CreateRobot(_ context.Context, robot harbor.RobotCreate) (harbor.Robot, error) {
	return harbor.Robot{ID: f.createdID, Name: robot.NameBase, RobotMetadata: robot.RobotMetadata}, nil
}

func (f *fakeHarbor) GetRobotByID(_ context.Context, id int64) (harbor.Robot, error) {
	robot, ok := f.robots[id]
	if !ok {
		return harbor.Robot{}, harbor.ErrRobotNotFound
	}
	return robot, nil
}

func (f *fakeHarbor) DeleteRobot(_ context.Context, id int64) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeHarbor) Ping(context.Context) error {
	return nil
}
