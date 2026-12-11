package main

import (
	"testing"

	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
	"github.com/RiskIdent/roboteer/v2/internal/config"
)

func TestExampleConfigIsValid(t *testing.T) {
	cfg, err := config.Load("roboteer.jsonnet")
	if err != nil {
		t.Fatalf("roboteer.jsonnet is invalid:\n%s", err)
	}
	entries, err := cfg.Evaluate(map[string]any{
		"repository":       "acme/deploy-tools",
		"repository_owner": "acme",
		"environment":      "harbor",
	})
	if err != nil {
		t.Fatalf("roboteer.jsonnet fails to evaluate:\n%s", err)
	}
	permissions, err := harbor.ParsePermissions(entries)
	if err != nil {
		t.Fatalf("roboteer.jsonnet returns invalid Harbor permissions:\n%s", err)
	}
	if permissions.IsZero() {
		t.Fatal("roboteer.jsonnet grants no permissions to an acme repository")
	}
}
