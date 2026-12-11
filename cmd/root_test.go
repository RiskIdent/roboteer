package cmd

import (
	"net/url"
	"testing"

	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
)

func TestNewBackend(t *testing.T) {
	if _, err := newBackend(CommonOptions{Harbor: harbor.Options{URL: &url.URL{}, Username: "admin"}}); err == nil {
		t.Error("want error when no backend URL is set")
	}

	b, err := newBackend(CommonOptions{Harbor: harbor.Options{
		URL:      &url.URL{Scheme: "https", Host: "harbor.example.com"},
		Username: "admin",
		Password: "secret",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if b.Name() != "Harbor" {
		t.Errorf("backend = %s, want Harbor", b.Name())
	}
}
