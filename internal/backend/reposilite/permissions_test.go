package reposilite

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func rawEntries(entries ...string) []json.RawMessage {
	raw := make([]json.RawMessage, len(entries))
	for i, entry := range entries {
		raw[i] = json.RawMessage(entry)
	}
	return raw
}

func TestParsePermissions(t *testing.T) {
	t.Parallel()
	got, err := ParsePermissions(rawEntries(
		`{"path": "/releases/com/acme/", "permissions": ["w", "r"]}`,
		`{"path": "/releases/com/acme/", "permissions": ["r"]}`,
		`{"path": "/private/", "permissions": ["r"]}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	want := Permissions{"/releases/com/acme/": {"r", "w"}, "/private/": {"r"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong permissions\nwant: %#v\ngot:  %#v", want, got)
	}
	wantRoutes := []route{{"/private/", []string{"r"}}, {"/releases/com/acme/", []string{"r", "w"}}}
	if routes := got.routes(); !reflect.DeepEqual(routes, wantRoutes) {
		t.Errorf("wrong routes\nwant: %#v\ngot:  %#v", wantRoutes, routes)
	}
}

func TestParsePermissionsErrors(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, entry string }{
		{"not an object", `"/releases"`},
		{"unknown field", `{"path": "/releases", "permissions": ["r"], "kind": "x"}`},
		{"no path", `{"permissions": ["r"]}`},
		{"relative path", `{"path": "releases", "permissions": ["r"]}`},
		{"long path", `{"path": "/` + strings.Repeat("a", maxRouteLen) + `", "permissions": ["r"]}`},
		{"no permissions", `{"path": "/releases", "permissions": []}`},
		{"unknown permission", `{"path": "/releases", "permissions": ["read"]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParsePermissions(rawEntries(test.entry)); err == nil {
				t.Fatal("want error, got nil")
			}
		})
	}
}
