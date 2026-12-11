package harbor

import (
	"net/url"

	"github.com/spf13/pflag"
)

// Options are the Harbor command-line flags.
type Options struct {
	URL      *url.URL `koanf:"harbor-url"`
	Username string   `koanf:"harbor-username"`
	Password string   `koanf:"harbor-password"`
}

func AddFlags(flags *pflag.FlagSet) {
	flags.String("harbor-url", "", "Harbor base URL, env: $ROBOTEER_HARBOR_URL")
	flags.String("harbor-username", "", "Harbor admin or robot username, env: $ROBOTEER_HARBOR_USERNAME")
	flags.String("harbor-password", "", "Harbor password, prefer the env var, env: $ROBOTEER_HARBOR_PASSWORD")
}
