package logger

import "testing"

func TestFlowYAML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"map", map[string][]string{"repository": {"pull", "list"}, "artifact": {"read"}}, "{artifact: [read], repository: [pull, list]}"},
		{"empty map", map[string][]string{}, "{}"},
		{"nil map", map[string][]string(nil), "{}"},
		{"string", "hello", "hello"},
		{"quoted string", "{repo}", "'{repo}'"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := flowYAML(tc.value)
			if got != tc.want {
				t.Errorf("wrong output\nwant: %s\ngot:  %s", tc.want, got)
			}
		})
	}
}
