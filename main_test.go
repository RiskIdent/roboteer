package main

import (
	"encoding/json"
	"testing"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
	"github.com/RiskIdent/roboteer/v2/internal/backend/reposilite"
	"github.com/RiskIdent/roboteer/v2/internal/config"
)

func TestExampleConfigsAreValid(t *testing.T) {
	tests := []struct {
		file        string
		environment string
		parse       func([]json.RawMessage) (backend.Permissions, error)
	}{
		{"roboteer-harbor.jsonnet", "harbor", func(e []json.RawMessage) (backend.Permissions, error) { return harbor.ParsePermissions(e) }},
		{"roboteer-reposilite.jsonnet", "maven", func(e []json.RawMessage) (backend.Permissions, error) { return reposilite.ParsePermissions(e) }},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			cfg, err := config.Load(tt.file)
			if err != nil {
				t.Fatalf("%s is invalid:\n%s", tt.file, err)
			}
			entries, err := cfg.Evaluate(map[string]any{
				"repository":       "acme/deploy-tools",
				"repository_owner": "acme",
				"environment":      tt.environment,
			})
			if err != nil {
				t.Fatalf("%s fails to evaluate:\n%s", tt.file, err)
			}
			permissions, err := tt.parse(entries)
			if err != nil {
				t.Fatalf("%s returns invalid permissions:\n%s", tt.file, err)
			}
			if permissions.IsZero() {
				t.Fatalf("%s grants no permissions to an acme repository", tt.file)
			}
		})
	}
}
