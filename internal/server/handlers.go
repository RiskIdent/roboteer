package server

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/RiskIdent/roboteer/v2/internal/config"
	"github.com/lestrrat-go/jwx/v4/jwt"
)

const (
	deleteTokenPrefix = "sha256:"
	apiV1Prefix       = "/api/roboteer/v1"
)

// maxBodyBytes is the largest request body that POST /token accepts
const maxBodyBytes = 64 << 10

// errInvalidDeleteCombo is the same for an unknown robot and a wrong delete
// token, so that callers can't use it to find out which robot IDs exist
const errInvalidDeleteCombo = "invalid robot ID and delete token combination"

type postRobotRequest struct {
	Name string `json:"name"`
}

type robotCredentials struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type postRobotResponse struct {
	Robot       robotCredentials `json:"robot"`
	DeleteToken string           `json:"deleteToken"`
}

var (
	unmonitoredPaths = []string{
		apiV1Prefix + "/health",
	}

	errNoPermissions  = errors.New("config grants no permissions to token")
	errEvaluateConfig = errors.New("evaluate permissions")

	now = time.Now // overridden in tests
)

func (s *Server) registerHandlers() {
	s.registerV1()
}

func (s *Server) registerV1() {
	r := s.router

	r.HandleFunc("POST "+apiV1Prefix+"/robot", s.postRobot)
	r.HandleFunc("DELETE "+apiV1Prefix+"/robot", s.deleteRobot)

	r.HandleFunc("GET "+apiV1Prefix+"/health", s.health)
}

func (s *Server) parseJWT(r *http.Request) (jwt.Token, error) {
	if len(s.JWTOptionsByIssuer) == 0 {
		return nil, errors.New("no OIDC issuers configured")
	}

	// This parse only selects the issuer's verification options. The token is
	// parsed and fully validated again below before any of its claims are used.
	unverified, err := jwt.ParseRequest(r, jwt.WithVerify(false), jwt.WithValidate(false))
	if err != nil {
		return nil, err
	}
	issuer, ok := unverified.Issuer()
	if !ok {
		return nil, errors.New("token has no issuer")
	}
	options, ok := s.JWTOptionsByIssuer[issuer]
	if !ok {
		return nil, fmt.Errorf("token has unknown issuer %q", issuer)
	}
	return jwt.ParseRequest(r, options...)
}

func (s *Server) postRobot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tok, err := s.parseJWT(r)
	if err != nil {
		s.Log.ErrorContext(ctx, "reject token", slog.Any("error", err))
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeProblem(w, http.StatusUnauthorized, "invalid or missing token")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			writeProblem(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeProblem(w, http.StatusBadRequest, "body must be valid JSON")
		return
	}

	var req postRobotRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeProblem(w, http.StatusBadRequest, "body must be valid JSON")
		return
	}
	sub, _ := tok.Subject()
	name := cmp.Or(req.Name, sub)
	if name == "" {
		s.Log.ErrorContext(ctx, "token has no sub claim and no name was provided in the request body")
		writeProblem(w, http.StatusBadRequest, "token has no sub claim, set name in the request body")
		return
	}

	deleteToken := rand.Text()
	robot, err := buildRobotCreate(robotCreateOptions{
		Config:      s.Config,
		Backend:     s.Backend,
		Token:       tok,
		Subject:     sub,
		Name:        name,
		DeleteToken: deleteToken,
		Version:     s.version,
		RobotTTL:    s.RobotTTL,
	})
	if errors.Is(err, errNoPermissions) {
		s.Log.ErrorContext(ctx, "reject token", slog.String("sub", sub), slog.Any("error", err))
		writeProblem(w, http.StatusForbidden, "token is not granted any permissions")
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "build robot create request", slog.Any("error", err))
		writeProblem(w, http.StatusInternalServerError, fmt.Sprintf("failed to evaluate permissions from config: %s", err))
		return
	}
	created, err := s.Backend.CreateRobot(ctx, robot)
	s.countRobotOp("create", err)
	if errors.Is(err, backend.ErrRobotExists) {
		s.Log.ErrorContext(ctx, "create robot account",
			slog.String("sub", sub),
			slog.Any("permissions", robot.Permissions),
			slog.Any("error", err),
		)
		writeProblem(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "create robot account",
			slog.String("sub", sub),
			slog.Any("permissions", robot.Permissions),
			slog.Any("error", err),
		)
		writeProblem(w, http.StatusBadGateway, fmt.Sprintf("failed to create robot account in %s: %s", s.Backend.Name(), err))
		return
	}
	s.Log.InfoContext(ctx, "created robot account",
		slog.String("sub", sub),
		slog.String("robotId", created.ID),
		slog.String("robotName", created.Name),
		slog.Any("permissions", robot.Permissions),
	)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(postRobotResponse{
		Robot: robotCredentials{
			ID:       created.ID,
			Username: created.Name,
			Password: created.Secret,
		},
		DeleteToken: deleteToken,
	})
}

type robotCreateOptions struct {
	Config      *config.Config
	Backend     backend.Backend
	Token       jwt.Token
	Subject     string
	Name        string
	DeleteToken string
	Version     string
	RobotTTL    time.Duration
}

func buildRobotCreate(options robotCreateOptions) (backend.RobotCreate, error) {
	entries, err := options.Config.Evaluate(maps.Collect(options.Token.Claims()))
	if err != nil {
		return backend.RobotCreate{}, fmt.Errorf("%w: %w", errEvaluateConfig, err)
	}
	permissions, err := options.Backend.ParsePermissions(entries)
	if err != nil {
		return backend.RobotCreate{}, fmt.Errorf("%w: %w", errEvaluateConfig, err)
	}
	if permissions.IsZero() {
		return backend.RobotCreate{}, errNoPermissions
	}

	hash := sha256.Sum256([]byte(options.DeleteToken))
	return backend.RobotCreate{
		NameBase:    options.Name,
		Permissions: permissions,
		Expiry:      now().Add(options.RobotTTL),
		Description: fmt.Sprintf("Robot account for OIDC user %q", cmp.Or(options.Subject, "(unknown JWT sub)")),
		DeleteToken: deleteTokenPrefix + hex.EncodeToString(hash[:]),
		ManagedBy:   "roboteer " + options.Version,
	}, nil
}

func (s *Server) deleteRobot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token, ok := bearerToken(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeProblem(w, http.StatusUnauthorized, "Authorization: Bearer <delete token> header is required")
		return
	}

	robotID := r.URL.Query().Get("robot_id")
	if robotID == "" {
		writeProblem(w, http.StatusBadRequest, "robot_id query parameter is required")
		return
	}

	rb, err := s.Backend.GetRobot(ctx, robotID)
	if errors.Is(err, backend.ErrRobotNotFound) {
		writeProblem(w, http.StatusForbidden, errInvalidDeleteCombo)
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "get robot account", slog.Any("error", err))
		writeProblem(w, http.StatusBadGateway, "failed to get robot account from "+s.Backend.Name())
		return
	}

	hash := sha256.Sum256([]byte(token))
	want := deleteTokenPrefix + hex.EncodeToString(hash[:])
	if subtle.ConstantTimeCompare([]byte(rb.DeleteToken), []byte(want)) != 1 {
		writeProblem(w, http.StatusForbidden, errInvalidDeleteCombo)
		return
	}

	err = s.Backend.DeleteRobot(ctx, robotID)
	s.countRobotOp("delete", err)
	if errors.Is(err, backend.ErrRobotNotFound) {
		writeProblem(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.Log.ErrorContext(ctx, "delete robot account", slog.Any("error", err))
		writeProblem(w, http.StatusBadGateway, "failed to delete robot account in "+s.Backend.Name())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// countRobotOp records the outcome of a Roboteer create or delete call.
// Requests rejected before reaching the backend are not counted here.
func (s *Server) countRobotOp(op string, err error) {
	result := "success"
	if err != nil {
		result = "failure"
	}
	s.robotOps.WithLabelValues(op, result).Inc()
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Backend.Ping(r.Context()); err != nil {
		s.Log.ErrorContext(r.Context(), "ping backend", slog.Any("error", err))
		writeProblem(w, http.StatusServiceUnavailable, "not healthy: failed to ping "+s.Backend.Name())
		return
	}
	w.WriteHeader(http.StatusOK)
}
