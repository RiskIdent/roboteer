// Package reposilite creates robot accounts as Reposilite access tokens.
// It requires Reposilite v3.6.0 or later.
package reposilite

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/retry"
	validation "github.com/go-ozzo/ozzo-validation/v4"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var _ backend.Backend = (*Backend)(nil)

const (
	// maxNameLen is one less than Reposilite's MAX_TOKEN_NAME, as Reposilite checks name.length < MAX_TOKEN_NAME.
	maxNameLen    = 254
	managedByName = "roboteer"

	endpointToken = "api/tokens"
)

var (
	// invalidNameChars also covers ':', as token names are basic auth usernames.
	invalidNameChars = regexp.MustCompile(`[^a-z0-9]+`)
	validName        = regexp.MustCompile(`^[a-z0-9-]+$`)
)

type Backend struct {
	baseURL  *url.URL
	username string
	password string
	http     *http.Client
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
	return &Backend{
		baseURL:  reposiliteURL,
		username: username,
		password: password,
		http: &http.Client{
			Transport: otelhttp.NewTransport(http.DefaultTransport),
			Timeout:   30 * time.Second,
		},
	}, nil
}

func (c *Backend) Name() string {
	return "Reposilite"
}

type tokenCreateRequest struct {
	Type        string    `json:"type"`
	Secret      string    `json:"secret"`
	Routes      []route   `json:"routes"`
	ExpiresAt   time.Time `json:"expiresAt,omitzero"`
	Description string    `json:"description"`
}

// tokenDetails skips the routes, as Reposilite's response shape for them
// differs from the request.
type tokenDetails struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (t tokenDetails) robot() backend.Robot {
	return backend.Robot{
		ID:            t.Name,
		Name:          t.Name,
		RobotMetadata: backend.ParseRobotMetadata(t.Description),
	}
}

// CreateRobot checks that the name is free first, as Reposilite would
// otherwise overwrite the existing token.
// It sends its own secret, so a retried PUT that overlaps a slow earlier attempt
// can't leave the token with a different secret than the one returned.
func (c *Backend) CreateRobot(ctx context.Context, robot backend.RobotCreate) (backend.Robot, error) {
	name := normalizeRobotName(robot.NameBase, strings.ToLower(rand.Text()[:8]))
	switch _, err := c.GetRobot(ctx, name); {
	case err == nil:
		return backend.Robot{}, backend.ErrRobotExists
	case !errors.Is(err, backend.ErrRobotNotFound):
		return backend.Robot{}, err
	}

	request := tokenCreateRequest{
		Type:        "PERSISTENT",
		Secret:      rand.Text(), // setting password explicitly, just in case there's a race condition of a timed-out HTTP request and a retry
		Routes:      robot.Permissions.(Permissions).routes(),
		ExpiresAt:   robot.Expiry.UTC().Truncate(time.Second),
		Description: robot.RobotMetadata.String(), //nolint:staticcheck // want to be explicit that we take the String from the embedded metadata only
	}
	if err := c.do(ctx, http.MethodPut, fmt.Sprintf("%s/%s", endpointToken, url.PathEscape(name)), request, nil); err != nil {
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
func (c *Backend) GetRobot(ctx context.Context, id string) (backend.Robot, error) {
	if !isValidName(id) {
		return backend.Robot{}, backend.ErrRobotNotFound
	}
	var resp tokenDetails
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("%s/%s", endpointToken, url.PathEscape(id)), nil, &resp); err != nil {
		if hasStatus(err, http.StatusForbidden) || hasStatus(err, http.StatusNotFound) {
			return backend.Robot{}, backend.ErrRobotNotFound
		}
		return backend.Robot{}, fmt.Errorf("get robot %q: %w", id, err)
	}
	return resp.robot(), nil
}

func (c *Backend) DeleteRobot(ctx context.Context, id string) error {
	if !isValidName(id) {
		return backend.ErrRobotNotFound
	}
	if err := c.do(ctx, http.MethodDelete, fmt.Sprintf("%s/%s", endpointToken, url.PathEscape(id)), nil, nil); err != nil {
		if hasStatus(err, http.StatusNotFound) {
			return backend.ErrRobotNotFound
		}
		return fmt.Errorf("delete robot %q: %w", id, err)
	}
	return nil
}

// isValidName rejects IDs that [normalizeRobotName] could never return,
// as they could otherwise change the request path.
func isValidName(id string) bool {
	return len(id) <= maxNameLen && validName.MatchString(id)
}

// Ping also checks that the credentials are for a manager token,
// as Reposilite responds 403 to non-managers for every token, which we treat as not found.
func (c *Backend) Ping(ctx context.Context) error {
	var resp struct {
		Permissions []struct {
			Identifier string `json:"identifier"`
		} `json:"permissions"`
	}
	if err := c.do(ctx, http.MethodGet, "api/auth/me", nil, &resp); err != nil {
		return fmt.Errorf("ping reposilite: %w", err)
	}
	for _, perm := range resp.Permissions {
		if perm.Identifier == "access-token:manager" {
			return nil
		}
	}
	return fmt.Errorf("ping reposilite: access token %q lacks the manager permission", c.username)
}

// CleanupRobots deletes every token created by roboteer whose expiry has passed,
// as Reposilite keeps expired tokens forever.
func (c *Backend) CleanupRobots(ctx context.Context, now time.Time) (int, error) {
	var tokens []tokenDetails
	if err := c.do(ctx, http.MethodGet, endpointToken, nil, &tokens); err != nil {
		return 0, fmt.Errorf("list robots: %w", err)
	}

	var errs []error
	deleted := 0
	for _, token := range tokens {
		rob := token.robot()
		manager, _, _ := strings.Cut(rob.ManagedBy, " ")
		if manager != managedByName || rob.Expiry.IsZero() || !rob.Expiry.Before(now) {
			continue
		}
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		if err := c.DeleteRobot(ctx, rob.ID); err != nil && !errors.Is(err, backend.ErrRobotNotFound) {
			errs = append(errs, fmt.Errorf("robot %q: %w", rob.Name, err))
			continue
		}
		deleted++
	}
	return deleted, errors.Join(errs...)
}

// apiError is Reposilite's error response.
type apiError struct {
	StatusCode int    `json:"-"`
	Message    string `json:"message"`
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Reposilite responded %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return fmt.Sprintf("Reposilite responded %d: %s", e.StatusCode, e.Message)
}

func hasStatus(err error, code int) bool {
	apiErr, ok := errors.AsType[*apiError](err)
	return ok && apiErr.StatusCode == code
}

// do sends a JSON request, retrying transient errors. All our requests are idempotent.
func (c *Backend) do(ctx context.Context, method, path string, body, result any) error {
	return retry.DefaultBackoff.Do(ctx, func(ctx context.Context) error {
		err := c.doOnce(ctx, method, path, body, result)
		if isTransient(err) {
			return retry.Again(err)
		}
		return err
	})
}

func (c *Backend) doOnce(ctx context.Context, method, path string, body, result any) error {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL.JoinPath(path).String(), reqBody)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.username, c.password)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		apiErr := &apiError{StatusCode: resp.StatusCode}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(apiErr) // the status code is enough without it
		return apiErr
	}
	if result == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// isTransient reports whether err is a network failure or a response
// that may succeed when tried again.
func isTransient(err error) bool {
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	apiErr, ok := errors.AsType[*apiError](err)
	if !ok {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		499: // Traefik/nginx "client closed request", e.g. on upstream connection timeout
		return true
	default:
		return apiErr.StatusCode >= 500
	}
}
