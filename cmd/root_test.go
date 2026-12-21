package cmd

import (
	"net/url"
	"testing"

	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
	"github.com/RiskIdent/roboteer/v2/internal/backend/reposilite"
)

func TestNewBackend(t *testing.T) {
	harborOpts := harbor.Options{URL: &url.URL{Scheme: "https", Host: "harbor.example.com"}, Username: "admin", Password: "secret"}
	reposiliteOpts := reposilite.Options{URL: &url.URL{Scheme: "https", Host: "maven.example.com"}, Username: "admin", Password: "secret"}

	if _, err := newBackend(CommonOptions{Harbor: harbor.Options{URL: &url.URL{}, Username: "admin"}}); err == nil {
		t.Error("want error when no backend URL is set")
	}
	if _, err := newBackend(CommonOptions{Harbor: harborOpts, Reposilite: reposiliteOpts}); err == nil {
		t.Error("want error when both backend URLs are set")
	}

	for _, want := range []struct {
		name string
		opt  CommonOptions
	}{
		{"Harbor", CommonOptions{Harbor: harborOpts}},
		{"Reposilite", CommonOptions{Reposilite: reposiliteOpts}},
	} {
		b, err := newBackend(want.opt)
		if err != nil {
			t.Fatal(err)
		}
		if b.Name() != want.name {
			t.Errorf("backend = %s, want %s", b.Name(), want.name)
		}
	}
}
