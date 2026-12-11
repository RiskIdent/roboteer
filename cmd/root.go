package cmd

import (
	"context"
	"errors"
	"os"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/backend/harbor"
	"github.com/RiskIdent/roboteer/v2/internal/version"
	promversion "github.com/prometheus/common/version"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// CommonOptions are the options shared by all subcommands.
type CommonOptions struct {
	LogLevel  string         `koanf:"log-level"`
	LogFormat string         `koanf:"log-format"`
	Harbor    harbor.Options `koanf:",squash"`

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
}

// newBackend picks the backend by which URL flag is set.
func newBackend(opt CommonOptions) (backend.Backend, error) {
	if opt.Harbor.URL != nil && opt.Harbor.URL.String() != "" {
		client, err := harbor.New(opt.Harbor.URL, opt.Harbor.Username, opt.Harbor.Password)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	return nil, errors.New("no backend configured, set --harbor-url")
}

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "roboteer",
	Short: "Create Harbor robot accounts from OIDC tokens.",
	Long: `Roboteer creates Harbor robot accounts for workloads presenting valid
OIDC tokens. The configured policy maps token claims to account permissions.`,
	Example: `# start the API
roboteer serve \
  --harbor-url 'https://harbor.example.com' \
  --harbor-username 'foo' \
  --harbor-password 'bar' \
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
