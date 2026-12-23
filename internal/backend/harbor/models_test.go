package harbor

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/go-openapi/strfmt"
	"github.com/goharbor/go-client/pkg/sdk/v2.0/models"
)

func TestHarborAccess(t *testing.T) {
	got := harborAccess(Access{
		"repository": {"pull", "push"},
		"artifact":   {"delete"},
	})

	access := make([]string, 0, len(got))
	for _, item := range got {
		access = append(access, item.Resource+":"+item.Action)
	}
	slices.Sort(access)
	want := []string{"artifact:delete", "repository:pull", "repository:push"}
	if !slices.Equal(access, want) {
		t.Errorf("wrong access\nwant: %v\ngot:  %v", want, access)
	}
}

func TestHarborAccessStableOrder(t *testing.T) {
	access := Access{
		"repository": {"push", "pull"}, // not sorted, to check that the order of actions is kept
		"artifact":   {"read", "delete"},
	}
	want := []string{"artifact:read", "artifact:delete", "repository:push", "repository:pull"}
	for i := range 1000 { // many times, as Go randomizes map iteration
		var got []string
		for _, item := range harborAccess(access) {
			got = append(got, item.Resource+":"+item.Action)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("wrong access on call %d\nwant: %v\ngot:  %v", i, want, got)
		}
	}
}

func TestRobotPermissions(t *testing.T) {
	got := robotPermissions(Permissions{
		System: Access{"project": {"create"}},
		AllProjects: Access{
			"repository": {"list"},
		},
		Projects: map[string]Access{
			"zeta":  {"repository": {"push"}},
			"alpha": {"repository": {"pull"}},
		},
	})

	if len(got) != 4 {
		t.Fatalf("permissions = %d, want 4: %#v", len(got), got)
	}
	want := []struct {
		kind      string
		namespace string
		resource  string
		action    string
	}{
		{kind: "system", namespace: "/", resource: "project", action: "create"},
		{kind: "project", namespace: "*", resource: "repository", action: "list"},
		{kind: "project", namespace: "alpha", resource: "repository", action: "pull"},
		{kind: "project", namespace: "zeta", resource: "repository", action: "push"},
	}
	for i, permission := range got {
		if permission.Kind != want[i].kind {
			t.Errorf("permission %d kind = %q, want %q", i, permission.Kind, want[i].kind)
		}
		if permission.Namespace != want[i].namespace {
			t.Errorf("permission %d namespace = %q, want %q", i, permission.Namespace, want[i].namespace)
		}
		if len(permission.Access) != 1 {
			t.Errorf("permission %d access = %d, want 1", i, len(permission.Access))
			continue
		}
		if permission.Access[0].Resource != want[i].resource || permission.Access[0].Action != want[i].action {
			t.Errorf("permission %d access = %s:%s, want %s:%s",
				i,
				permission.Access[0].Resource,
				permission.Access[0].Action,
				want[i].resource,
				want[i].action,
			)
		}
	}
}

func TestRobotPermissionsEmpty(t *testing.T) {
	if got := robotPermissions(Permissions{}); len(got) != 0 {
		t.Errorf("permissions = %#v, want none", got)
	}
}

func TestParseRobotMetadata(t *testing.T) {
	creation := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	early := creation.Add(time.Hour)
	tests := []struct {
		name     string
		input    string
		duration *int64
		want     backend.RobotMetadata
	}{
		{
			name:     "early expiry overrides duration",
			input:    "expiry: 2026-11-18T13:00:00Z\n",
			duration: new(int64(2)),
			want:     backend.RobotMetadata{Expiry: early},
		},
		{
			name:     "duration fallback",
			input:    "desc: hello\n",
			duration: new(int64(2)),
			want:     backend.RobotMetadata{Description: "hello", Expiry: creation.Add(48 * time.Hour)},
		},
		{name: "never expires", input: "desc: hello\n", duration: new(int64(-1)), want: backend.RobotMetadata{Description: "hello"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := parseRobotMetadata(test.input, strfmt.DateTime(creation), test.duration)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("wrong result\nwant: %#v\ngot:  %#v", test.want, got)
			}
		})
	}
}

func TestNewRobotFromResponse(t *testing.T) {
	creation := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	got := NewRobotFromResponse(&models.Robot{
		ID:           42,
		Name:         "robot$example",
		Secret:       "secret",
		CreationTime: strfmt.DateTime(creation),
		Description:  "desc: hello\ndeleteToken: token\n",
		Duration:     new(int64(2)),
	})
	want := backend.Robot{
		ID:          "42",
		Name:        "robot$example",
		Secret:      "secret",
		Description: "hello",
		Expiry:      creation.Add(48 * time.Hour),
		DeleteToken: "token",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong result\nwant: %#v\ngot:  %#v", want, got)
	}
}
