package cmd

import (
	"context"
	"errors"
	"net/url"
	"os"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
	"github.com/RiskIdent/roboteer/v2/internal/backend/reposilite"
	"github.com/RiskIdent/roboteer/v2/internal/version"
	promversion "github.com/prometheus/common/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// CommonOptions are the options shared by all subcommands.
type CommonOptions struct {
	LogLevel   string             `koanf:"log-level"`
	LogFormat  string             `koanf:"log-format"`
	Harbor     harbor.Options     `koanf:",squash"`
	Reposilite reposilite.Options `koanf:",squash"`

	Help bool `koanf:"help"` // ignored, but added to keep "ErrorUnused" happy
}

var CommonDefaults = CommonOptions{
	LogLevel:  "info",
	LogFormat: "json",
}

func addCommonFlags(flags *pflag.FlagSet) {
	flags.String("log-level", CommonDefaults.LogLevel, "log level, env: $ROBOTEER_LOG_LEVEL")
	flags.String("log-format", CommonDefaults.LogFormat, "log format, env: $ROBOTEER_LOG_FORMAT")
	harbor.AddFlags(flags)
	reposilite.AddFlags(flags)
}

// newBackend picks the backend by which URL flag is set.
func newBackend(opt CommonOptions) (backend.Backend, error) {
	useHarbor := isSet(opt.Harbor.URL)
	useReposilite := isSet(opt.Reposilite.URL)
	switch {
	case useHarbor && useReposilite:
		return nil, errors.New("only one backend can be used at a time, only set either --harbor-url or --reposilite-url")
	case useHarbor:
		client, err := harbor.New(opt.Harbor.URL, opt.Harbor.Username, opt.Harbor.Password)
		if err != nil {
			return nil, err
		}
		return client, nil
	case useReposilite:
		client, err := reposilite.New(opt.Reposilite.URL, opt.Reposilite.Username, opt.Reposilite.Password)
		if err != nil {
			return nil, err
		}
		return client, nil
	default:
		return nil, errors.New("no backend configured, set --harbor-url or --reposilite-url")
	}
}

func isSet(u *url.URL) bool {
	return u != nil && u.String() != ""
}

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "roboteer",
	Short: "Create Harbor or Reposilite robot accounts from OIDC tokens.",
	Long: `Roboteer creates Harbor robot accounts or Reposilite access tokens for
workloads presenting valid OIDC tokens. The configured policy maps token
claims to account permissions.

Each server targets one backend, picked by which of --harbor-url or
--reposilite-url is set.`,
	Example: `# start the API for Harbor
roboteer serve \
  --harbor-url 'https://harbor.example.com' \
  --harbor-username 'foo' \
  --harbor-password 'bar' \
  --oidc-issuer https://token.actions.githubusercontent.com

# start the API for Reposilite
roboteer serve \
  --reposilite-url 'https://maven.example.com' \
  --reposilite-username 'foo' \
  --reposilite-password 'bar' \
  --oidc-issuer https://token.actions.githubusercontent.com`,
	SilenceUsage: true,
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the rootCmd.
func Execute(ctx context.Context) {
	rootCmd.Version = version.Get()
	promversion.Version = rootCmd.Version
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
