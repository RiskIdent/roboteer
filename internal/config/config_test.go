package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func TestEvaluate(t *testing.T) {
	t.Parallel()
	cfg := mustParse(t, `
		function(claims) [
		  { repo: claims.repo, actions: ['pull'] },
		  if claims.repo == 'other' then 'skipped',
		  null,
		  'text',
		]
	`)
	got, err := cfg.Evaluate(map[string]any{"repo": "web"})
	if err != nil {
		t.Fatal(err)
	}
	want := []json.RawMessage{
		json.RawMessage(`{"actions":["pull"],"repo":"web"}`),
		json.RawMessage(`"text"`),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong entries\nwant: %s\ngot:  %s", want, got)
	}
}

func TestEvaluateConcurrently(t *testing.T) {
	t.Parallel()
	cfg := mustParse(t, `function(claims) [claims.repo]`)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := cfg.Evaluate(map[string]any{"repo": "web"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestEvaluateErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		source string
	}{
		{name: "not a list", source: `function(claims) { kind: 'system' }`},
		{name: "missing claim", source: `function(claims) [claims.missing]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, err := mustParse(t, test.source).Evaluate(map[string]any{}); err == nil {
				t.Fatal("want error, got nil")
			}
		})
	}
}

func TestParseRejectsSyntaxError(t *testing.T) {
	t.Parallel()
	if _, err := Parse("test.jsonnet", []byte(`function(claims) [`)); err == nil {
		t.Fatal("want error, got nil")
	}
}

func mustParse(t *testing.T, source string) *Config {
	t.Helper()
	cfg, err := Parse("test.jsonnet", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestImportsAreReadOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	libPath := filepath.Join(dir, "roles.libsonnet")
	writeFile(t, libPath, `{ pull: { repository: ['pull'] } }`)
	mainPath := filepath.Join(dir, "roboteer.jsonnet")
	writeFile(t, mainPath, `
		local roles = import 'roles.libsonnet';
		function(claims) [roles.pull]
	`)
	cfg, err := Load(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, libPath, `{ pull: { repository: ['push'] } }`)
	cfg.runtimes = sync.Pool{} // force a new runtime, which must still see the old file

	got, err := cfg.Evaluate(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	want := []json.RawMessage{json.RawMessage(`{"repository":["pull"]}`)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrong entries\nwant: %s\ngot:  %s", want, got)
	}
}

func TestParseRejectsMissingImport(t *testing.T) {
	t.Parallel()
	source := `local roles = import 'missing.libsonnet'; function(claims) []`
	if _, err := Parse(filepath.Join(t.TempDir(), "roboteer.jsonnet"), []byte(source)); err == nil {
		t.Fatal("want error, got nil")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
