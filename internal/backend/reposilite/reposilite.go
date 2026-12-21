// Package reposilite creates robot accounts as Reposilite access tokens.
// It requires Reposilite v3.6.0 or later.
package reposilite

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	validation "github.com/go-ozzo/ozzo-validation/v4"
)

var _ backend.Backend = (*Backend)(nil)

const (
	// maxNameLen is one less than Reposilite's MAX_TOKEN_NAME, as Reposilite checks name.length < MAX_TOKEN_NAME.
	maxNameLen    = 254
	managedByName = "roboteer"
)

var (
	// invalidNameChars also covers ':', as token names are basic auth usernames.
	invalidNameChars = regexp.MustCompile(`[^a-z0-9]+`)
	validName        = regexp.MustCompile(`^[a-z0-9-]+$`)
)

type Backend struct {
	api API
}

func New(reposiliteURL *url.URL, username, password string) (*Backend, error) {
	if err := (validation.Errors{
		"url":      validation.Validate(reposiliteURL, validation.Required),
		"username": validation.Validate(username, validation.Required),
		"password": validation.Validate(password, validation.Required),
	}).Filter(); err != nil {
		return nil, fmt.Errorf("reposilite config: %w", err)
	}
	if reposiliteURL.Scheme == "" || reposiliteURL.Host == "" {
		return nil, fmt.Errorf("reposilite url %q must include scheme and host, e.g. https://maven.example.com", reposiliteURL)
	}
	return &Backend{api: newHTTPAPI(reposiliteURL, username, password)}, nil
}

func (b *Backend) Name() string {
	return "Reposilite"
}

// CreateRobot checks that the name is free first, as Reposilite would
// otherwise overwrite the existing token.
func (b *Backend) CreateRobot(ctx context.Context, robot backend.RobotCreate) (backend.Robot, error) {
	name := normalizeRobotName(robot.NameBase, strings.ToLower(rand.Text()[:8]))
	switch _, err := b.GetRobot(ctx, name); {
	case err == nil:
		return backend.Robot{}, backend.ErrRobotExists
	case !errors.Is(err, backend.ErrRobotNotFound):
		return backend.Robot{}, err
	}

	request := TokenCreateRequest{
		Type: "PERSISTENT",
		// Our own secret, as Reposilite generates a new one on every PUT without it.
		// A retried PUT that overlaps a slow earlier attempt could otherwise
		// leave the token with a different secret than the one we return.
		Secret:      rand.Text(),
		Routes:      robot.Permissions.(Permissions).routes(),
		ExpiresAt:   robot.Expiry.UTC().Truncate(time.Second),
		Description: robot.RobotMetadata.String(), //nolint:staticcheck // want to be explicit that we take the String from the embedded metadata only
	}
	if err := b.api.PutToken(ctx, name, request); err != nil {
		return backend.Robot{}, fmt.Errorf("create robot: %w", err)
	}
	return backend.Robot{
		ID:            name,
		Name:          name,
		Secret:        request.Secret,
		RobotMetadata: robot.RobotMetadata,
	}, nil
}

// normalizeRobotName turns any identifier into a valid Reposilite token name.
func normalizeRobotName(base, suffix string) string {
	base = strings.Trim(invalidNameChars.ReplaceAllString(strings.ToLower(base), "-"), "-")
	base = strings.TrimRight(base[:min(len(base), maxNameLen-len(suffix)-1)], "-")
	if base == "" {
		return suffix
	}
	return base + "-" + suffix
}

// GetRobot treats 403 as not found, as that's what Reposilite responds
// with for missing tokens, even to managers.
func (b *Backend) GetRobot(ctx context.Context, id string) (backend.Robot, error) {
	if !isValidName(id) {
		return backend.Robot{}, backend.ErrRobotNotFound
	}
	token, err := b.api.GetToken(ctx, id)
	if err != nil {
		if APIErrorHasStatus(err, http.StatusForbidden) || APIErrorHasStatus(err, http.StatusNotFound) {
			return backend.Robot{}, backend.ErrRobotNotFound
		}
		return backend.Robot{}, fmt.Errorf("get robot %q: %w", id, err)
	}
	return robotFromToken(token), nil
}

func robotFromToken(t TokenDetails) backend.Robot {
	return backend.Robot{
		ID:            t.Name,
		Name:          t.Name,
		RobotMetadata: backend.ParseRobotMetadata(t.Description),
	}
}

func (b *Backend) DeleteRobot(ctx context.Context, id string) error {
	if !isValidName(id) {
		return backend.ErrRobotNotFound
	}
	if err := b.api.DeleteToken(ctx, id); err != nil {
		if APIErrorHasStatus(err, http.StatusNotFound) {
			return backend.ErrRobotNotFound
		}
		return fmt.Errorf("delete robot %q: %w", id, err)
	}
	return nil
}

// isValidName rejects IDs that [normalizeRobotName] could never return,
// so they're reported as not found without asking Reposilite.
func isValidName(id string) bool {
	return len(id) <= maxNameLen && validName.MatchString(id)
}

// Ping also checks that the credentials are for a manager token,
// as Reposilite responds 403 to non-managers for every token, which we treat as not found.
func (b *Backend) Ping(ctx context.Context) error {
	me, err := b.api.GetAuthMe(ctx)
	if err != nil {
		return fmt.Errorf("ping reposilite: %w", err)
	}
	for _, perm := range me.Permissions {
		if perm.Identifier == "access-token:manager" {
			return nil
		}
	}
	return errors.New("ping reposilite: the access token lacks the manager permission")
}

// CleanupRobots deletes every token created by roboteer whose expiry has passed,
// as Reposilite keeps expired tokens forever.
func (b *Backend) CleanupRobots(ctx context.Context, now time.Time) (int, error) {
	tokens, err := b.api.ListTokens(ctx)
	if err != nil {
		return 0, fmt.Errorf("list robots: %w", err)
	}

	var errs []error
	deleted := 0
	for _, token := range tokens {
		rob := robotFromToken(token)
		manager, _, _ := strings.Cut(rob.ManagedBy, " ")
		if manager != managedByName || rob.Expiry.IsZero() || !rob.Expiry.Before(now) {
			continue
		}
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		if err := b.DeleteRobot(ctx, rob.ID); err != nil && !errors.Is(err, backend.ErrRobotNotFound) {
			errs = append(errs, fmt.Errorf("robot %q: %w", rob.Name, err))
			continue
		}
		deleted++
	}
	return deleted, errors.Join(errs...)
}
