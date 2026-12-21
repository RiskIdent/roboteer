package reposilite

import (
	"net/url"

	"github.com/spf13/pflag"
)

// Options are the Reposilite command-line flags.
type Options struct {
	URL      *url.URL `koanf:"reposilite-url"`
	Username string   `koanf:"reposilite-username"`
	Password string   `koanf:"reposilite-password"`
}

func AddFlags(flags *pflag.FlagSet) {
	flags.String("reposilite-url", "", "Reposilite base URL, env: $ROBOTEER_REPOSILITE_URL")
	flags.String("reposilite-username", "", "Reposilite manager token name, env: $ROBOTEER_REPOSILITE_USERNAME")
	flags.String("reposilite-password", "", "Reposilite manager token secret, prefer the env var, env: $ROBOTEER_REPOSILITE_PASSWORD")
}
