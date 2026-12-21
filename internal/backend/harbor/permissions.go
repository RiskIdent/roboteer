package harbor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/logger"
	"github.com/RiskIdent/roboteer/v2/internal/util"
)

var _ backend.Permissions = Permissions{}

// Permissions are the permissions granted to one robot account.
// Actions are sorted and without duplicates.
type Permissions struct {
	Projects    map[string]Access `json:"projects" yaml:"projects"`
	AllProjects Access            `json:"allProjects" yaml:"allProjects"`
	System      Access            `json:"system" yaml:"system"`
}

// Access maps Harbor resources to actions, such as {"repository": ["pull", "push"]}.
type Access map[string]util.Set[string]

func (c *Backend) ParsePermissions(entries []json.RawMessage) (backend.Permissions, error) {
	return ParsePermissions(entries)
}

// ParsePermissions parses and merges config entries of this shape:
//
//	{ kind: 'project', namespace: 'acme', access: { repository: ['pull'] } }
//
// See the package [github.com/RiskIdent/roboteer/v2/internal/config].
func ParsePermissions(entries []json.RawMessage) (Permissions, error) {
	var p Permissions
	for _, entry := range entries {
		if err := p.addJSON(entry); err != nil {
			return Permissions{}, fmt.Errorf("permission %s: %w", entry, err)
		}
	}
	return p, nil
}

// IsZero reports whether no permissions are granted.
func (p Permissions) IsZero() bool {
	return len(p.Projects) == 0 && len(p.AllProjects) == 0 && len(p.System) == 0
}

// LogValue implements [slog.LogValuer], for the audit log.
// Empty categories are logged as {} instead of null.
func (p Permissions) LogValue() slog.Value {
	p.Projects = emptyIfNil(p.Projects)
	p.AllProjects = emptyIfNil(p.AllProjects)
	p.System = emptyIfNil(p.System)
	return logger.FlowYAMLValue(p)
}

func emptyIfNil[M ~map[K]V, K comparable, V any](m M) M {
	if m == nil {
		return M{}
	}
	return m
}

type permissionEntry struct {
	Kind      string              `json:"kind"`
	Namespace string              `json:"namespace"`
	Access    map[string][]string `json:"access"`
}

func (p *Permissions) addJSON(entryJSON json.RawMessage) error {
	var entry permissionEntry
	decoder := json.NewDecoder(bytes.NewReader(entryJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entry); err != nil {
		return err
	}
	return p.add(entry)
}

func (p *Permissions) add(entry permissionEntry) error {
	if err := validateAccess(entry.Access); err != nil {
		return err
	}
	switch entry.Kind {
	case "system":
		if entry.Namespace != "" && entry.Namespace != "/" {
			return errors.New(`system permissions must have no namespace, or "/"`)
		}
		p.System.add(entry.Access)
	case "project":
		switch entry.Namespace {
		case "":
			return errors.New("project permissions require a namespace")
		case "*":
			p.AllProjects.add(entry.Access)
		default:
			if p.Projects == nil {
				p.Projects = make(map[string]Access)
			}
			access := p.Projects[entry.Namespace]
			access.add(entry.Access)
			p.Projects[entry.Namespace] = access
		}
	default:
		return fmt.Errorf(`unknown kind %q, must be "project" or "system"`, entry.Kind)
	}
	return nil
}

func validateAccess(access map[string][]string) error {
	if len(access) == 0 {
		return errors.New("access must not be empty")
	}
	for _, resource := range slices.Sorted(maps.Keys(access)) {
		if resource == "" {
			return errors.New("access resource must not be empty")
		}
		actions := access[resource]
		if len(actions) == 0 {
			return fmt.Errorf("access %q must have at least one action", resource)
		}
		if slices.Contains(actions, "") {
			return fmt.Errorf("access %q must not have an empty action", resource)
		}
	}
	return nil
}

func (a *Access) add(other map[string][]string) {
	if *a == nil {
		*a = make(Access, len(other))
	}
	for resource, actions := range other {
		merged := (*a)[resource]
		merged.AddSeq(slices.Values(actions))
		slices.Sort(merged)
		(*a)[resource] = merged
	}
}
