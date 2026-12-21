package reposilite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/retry"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const endpointTokens = "api/tokens"

// API is the part of Reposilite's REST API that [Backend] uses.
// Errors from Reposilite responses are of type [*apiError].
type API interface {
	GetToken(ctx context.Context, name string) (TokenDetails, error)
	ListTokens(ctx context.Context) ([]TokenDetails, error)
	PutToken(ctx context.Context, name string, request TokenCreateRequest) error
	DeleteToken(ctx context.Context, name string) error
	GetAuthMe(ctx context.Context) (AuthMe, error)
}

type TokenCreateRequest struct {
	Type        string    `json:"type"`
	Secret      string    `json:"secret"`
	Routes      []route   `json:"routes"`
	ExpiresAt   time.Time `json:"expiresAt,omitzero"`
	Description string    `json:"description"`
}

// TokenDetails skips the routes, as Reposilite's response shape for them
// differs from the request.
type TokenDetails struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type AuthMe struct {
	Permissions []authMePermission `json:"permissions"`
}

type authMePermission struct {
	Identifier string `json:"identifier"`
}

var _ API = (*HTTPAPI)(nil)

type HTTPAPI struct {
	baseURL  *url.URL
	username string
	password string
	http     *http.Client
}

func newHTTPAPI(baseURL *url.URL, username, password string) *HTTPAPI {
	return &HTTPAPI{
		baseURL:  baseURL,
		username: username,
		password: password,
		http: &http.Client{
			Transport: otelhttp.NewTransport(http.DefaultTransport),
			Timeout:   30 * time.Second,
		},
	}
}

func (api *HTTPAPI) GetToken(ctx context.Context, name string) (TokenDetails, error) {
	var resp TokenDetails
	err := api.do(ctx, http.MethodGet, "api/tokens/"+url.PathEscape(name), nil, &resp)
	return resp, err
}

func (api *HTTPAPI) ListTokens(ctx context.Context) ([]TokenDetails, error) {
	var resp []TokenDetails
	err := api.do(ctx, http.MethodGet, endpointTokens, nil, &resp)
	return resp, err
}

func (api *HTTPAPI) PutToken(ctx context.Context, name string, request TokenCreateRequest) error {
	return api.do(ctx, http.MethodPut, "api/tokens/"+url.PathEscape(name), request, nil)
}

func (api *HTTPAPI) DeleteToken(ctx context.Context, name string) error {
	return api.do(ctx, http.MethodDelete, "api/tokens/"+url.PathEscape(name), nil, nil)
}

func (api *HTTPAPI) GetAuthMe(ctx context.Context) (AuthMe, error) {
	var resp AuthMe
	err := api.do(ctx, http.MethodGet, "api/auth/me", nil, &resp)
	return resp, err
}

func (api *HTTPAPI) do(ctx context.Context, method, path string, body, result any) error {
	return retry.DefaultBackoff.Do(ctx, func(ctx context.Context) error {
		err := api.doOnce(ctx, method, path, body, result)
		if isTransient(err) {
			return retry.Again(err)
		}
		return err
	})
}

func (api *HTTPAPI) doOnce(ctx context.Context, method, path string, body, result any) error {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, api.baseURL.JoinPath(path).String(), reqBody)
	if err != nil {
		return err
	}
	req.SetBasicAuth(api.username, api.password)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := api.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		apiErr := &APIError{StatusCode: resp.StatusCode}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(apiErr) // the status code is enough without it
		return apiErr
	}
	if result == nil {
		// drain the response, as otherwise Go wouldn't reuse the TCP connection on later requests,
		// even though we're closing the body in a defer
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
	apiErr, ok := errors.AsType[*APIError](err)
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

// APIError is Reposilite's error response.
type APIError struct {
	StatusCode int    `json:"-"`
	Message    string `json:"message"`
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Reposilite responded %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return fmt.Sprintf("Reposilite responded %d: %s", e.StatusCode, e.Message)
}

func APIErrorHasStatus(err error, code int) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.StatusCode == code
}
