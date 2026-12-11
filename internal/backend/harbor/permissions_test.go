package harbor

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/RiskIdent/roboteer/v2/internal/config"
)

func TestParsePermissions(t *testing.T) {
	t.Parallel()
	entries := evaluateConfig(t, `
		local lib = {
		  project(name, access):: { kind: 'project', namespace: name, access: access },
		  allProjects(access):: self.project('*', access),
		  system(access):: { kind: 'system', access: access },
		};
		function(claims) [
		  lib.project('web', { repository: ['push', 'pull'] }),
		  lib.project('web', { repository: ['pull'], artifact: ['read'] }),
		  lib.allProjects({ repository: ['pull'] }),
		  lib.system({ label: ['create'] }),
		  { kind: 'system', namespace: '/', access: { label: ['update'] } },
		]
	`)
	got, err := ParsePermissions(entries)
	if err != nil {
		t.Fatal(err)
	}
	want := Permissions{
		Projects:    map[string]Access{"web": {"repository": {"pull", "push"}, "artifact": {"read"}}},
		AllProjects: Access{"repository": {"pull"}},
		System:      Access{"label": {"create", "update"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong permissions\nwant: %#v\ngot:  %#v", want, got)
	}
}

func TestParsePermissionsErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		source string
	}{
		{name: "not an object", source: `function(claims) ['system']`},
		{name: "unknown field", source: `function(claims) [{ kind: 'system', access: { a: ['b'] }, extra: 1 }]`},
		{name: "unknown kind", source: `function(claims) [{ kind: 'robot', access: { a: ['b'] } }]`},
		{name: "project without namespace", source: `function(claims) [{ kind: 'project', access: { a: ['b'] } }]`},
		{name: "system with namespace", source: `function(claims) [{ kind: 'system', namespace: 'x', access: { a: ['b'] } }]`},
		{name: "empty access", source: `function(claims) [{ kind: 'system', access: {} }]`},
		{name: "empty actions", source: `function(claims) [{ kind: 'system', access: { a: [] } }]`},
		{name: "null actions", source: `function(claims) [{ kind: 'system', access: { a: null } }]`},
		{name: "empty action", source: `function(claims) [{ kind: 'system', access: { a: [''] } }]`},
		{name: "empty resource", source: `function(claims) [{ kind: 'system', access: { '': ['b'] } }]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParsePermissions(evaluateConfig(t, test.source)); err == nil {
				t.Fatal("want error, got nil")
			}
		})
	}
}

func evaluateConfig(t *testing.T, source string) []json.RawMessage {
	t.Helper()
	cfg, err := config.Parse("test.jsonnet", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := cfg.Evaluate(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestPermissionsLogValue(t *testing.T) {
	t.Parallel()
	permissions := Permissions{
		Projects:    map[string]Access{"web": {"repository": {"pull", "push"}, "artifact": {"read"}}},
		AllProjects: Access{"repository": {"pull"}},
	}
	withoutTime := &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return attr
		},
	}
	tests := []struct {
		name       string
		newHandler func(w io.Writer) slog.Handler
		want       string
	}{
		{
			name:       "text",
			newHandler: func(w io.Writer) slog.Handler { return slog.NewTextHandler(w, withoutTime) },
			want:       `level=INFO msg=created permissions="{projects: {web: {artifact: [read], repository: [pull, push]}}, allProjects: {repository: [pull]}, system: {}}"` + "\n",
		},
		{
			name:       "json",
			newHandler: func(w io.Writer) slog.Handler { return slog.NewJSONHandler(w, withoutTime) },
			want:       `{"level":"INFO","msg":"created","permissions":{"projects":{"web":{"artifact":["read"],"repository":["pull","push"]}},"allProjects":{"repository":["pull"]},"system":{}}}` + "\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			slog.New(test.newHandler(&buf)).InfoContext(t.Context(), "created", slog.Any("permissions", permissions))
			if got := buf.String(); got != test.want {
				t.Errorf("wrong log output\nwant: %s\ngot:  %s", test.want, got)
			}
		})
	}
}
