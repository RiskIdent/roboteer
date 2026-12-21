package reposilite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/logger"
	"github.com/RiskIdent/roboteer/v2/internal/util"
)

// maxRouteLen is Reposilite's MAX_ROUTE_LENGTH.
const maxRouteLen = 1024

var _ backend.Permissions = Permissions{}

// Permissions maps route paths to the sorted permissions on them,
// "r" (read) and "w" (write).
type Permissions map[string]util.Set[string]

func (c *Backend) ParsePermissions(entries []json.RawMessage) (backend.Permissions, error) {
	return ParsePermissions(entries)
}

// ParsePermissions parses and merges config entries of this shape,
// which is the same as a route in Reposilite's token API:
//
//	{ path: '/releases/com/acme/', permissions: ['r', 'w'] }
//
// See the package [github.com/RiskIdent/roboteer/v2/internal/config].
func ParsePermissions(entries []json.RawMessage) (Permissions, error) {
	var p Permissions
	for _, entry := range entries {
		if err := p.addJSON(entry); err != nil {
			return nil, fmt.Errorf("permission %s: %w", entry, err)
		}
	}
	return p, nil
}

// IsZero reports whether no permissions are granted.
func (p Permissions) IsZero() bool {
	return len(p) == 0
}

// LogValue implements [slog.LogValuer], for the audit log.
func (p Permissions) LogValue() slog.Value {
	if p == nil {
		p = Permissions{}
	}
	return logger.FlowYAMLValue(map[string]util.Set[string](p))
}

type route struct {
	Path        string   `json:"path"`
	Permissions []string `json:"permissions"`
}

func (p *Permissions) addJSON(entryJSON json.RawMessage) error {
	var entry route
	decoder := json.NewDecoder(bytes.NewReader(entryJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entry); err != nil {
		return err
	}
	if err := validateRoute(entry); err != nil {
		return err
	}
	if *p == nil {
		*p = make(Permissions)
	}
	merged := (*p)[entry.Path]
	merged.AddSeq(slices.Values(entry.Permissions))
	slices.Sort(merged)
	(*p)[entry.Path] = merged
	return nil
}

func validateRoute(r route) error {
	switch {
	case !strings.HasPrefix(r.Path, "/"):
		return errors.New(`path must start with "/"`)
	case len(r.Path) > maxRouteLen:
		return fmt.Errorf("path must be at most %d characters", maxRouteLen)
	case len(r.Permissions) == 0:
		return errors.New("permissions must not be empty")
	}
	for _, perm := range r.Permissions {
		if perm != "r" && perm != "w" {
			return fmt.Errorf(`unknown permission %q, must be "r" or "w"`, perm)
		}
	}
	return nil
}

// routes are sorted by path, for predictable requests.
func (p Permissions) routes() []route {
	routes := make([]route, 0, len(p))
	for _, path := range slices.Sorted(maps.Keys(p)) {
		routes = append(routes, route{Path: path, Permissions: p[path]})
	}
	return routes
}
