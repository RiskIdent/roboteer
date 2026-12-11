// Package backend defines the service that roboteer creates robot accounts in.
package backend

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

var (
	ErrRobotExists   = errors.New("robot account already exists")
	ErrRobotNotFound = errors.New("robot account not found")
)

// Backend manages robot accounts in one service, such as Harbor.
type Backend interface {
	// Name is the service's name, as shown to users.
	Name() string
	// ParsePermissions parses the entries returned by the config,
	// see [github.com/RiskIdent/roboteer/v2/internal/config.Config.Evaluate].
	ParsePermissions(entries []json.RawMessage) (Permissions, error)
	// CreateRobot returns [ErrRobotExists] if it couldn't find a free name.
	// The robot's permissions must be from this backend's ParsePermissions, or it may panic.
	CreateRobot(ctx context.Context, robot RobotCreate) (Robot, error)
	// GetRobot returns [ErrRobotNotFound] for unknown IDs,
	// including IDs that the backend could never have returned.
	GetRobot(ctx context.Context, id string) (Robot, error)
	// DeleteRobot returns [ErrRobotNotFound] for unknown IDs,
	// including IDs that the backend could never have returned.
	DeleteRobot(ctx context.Context, id string) error
	// CleanupRobots deletes the robot accounts that roboteer created and that expired before now.
	// It returns how many it deleted, and keeps going when single deletions fail.
	CleanupRobots(ctx context.Context, now time.Time) (int, error)
	// Ping checks that the service is reachable.
	Ping(ctx context.Context) error
}

type RobotCreate struct {
	// NameBase is turned into a name that the service accepts, and that is unique.
	NameBase string
	RobotMetadata
	Permissions Permissions
}

type Robot struct {
	// ID is only meaningful to the backend that returned it.
	ID     string
	Name   string
	Secret string
	RobotMetadata
}

// Permissions are what a backend grants to a robot account.
// Only the backend that parsed them knows their content.
type Permissions interface {
	// IsZero reports whether no permissions are granted.
	IsZero() bool
	// LogValue is for the audit log.
	slog.LogValuer
}
