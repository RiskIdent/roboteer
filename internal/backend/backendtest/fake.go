// Package backendtest provides an in-memory [backend.Backend] for tests.
package backendtest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
)

var _ backend.Backend = (*Fake)(nil)

// Fake is an in-memory [backend.Backend]. The zero value is ready to use.
//
// It assigns robot IDs in sequence, starting at "1",
// so tests can refer to the robot accounts they created.
type Fake struct {
	mu     sync.Mutex
	robots map[string]backend.Robot
	lastID int
}

func (f *Fake) Name() string {
	return "Fake"
}

// ParsePermissions requires every entry to be a string.
func (f *Fake) ParsePermissions(entries []json.RawMessage) (backend.Permissions, error) {
	permissions := make(Permissions, len(entries))
	for i, entry := range entries {
		if err := json.Unmarshal(entry, &permissions[i]); err != nil {
			return nil, fmt.Errorf("permission %s: %w", entry, err)
		}
	}
	return permissions, nil
}

func (f *Fake) CreateRobot(_ context.Context, robot backend.RobotCreate) (backend.Robot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.robots == nil {
		f.robots = make(map[string]backend.Robot)
	}
	f.lastID++
	created := backend.Robot{
		ID:            strconv.Itoa(f.lastID),
		Name:          robot.NameBase,
		Secret:        rand.Text(),
		RobotMetadata: robot.RobotMetadata,
	}
	f.robots[created.ID] = created
	return created, nil
}

func (f *Fake) GetRobot(_ context.Context, id string) (backend.Robot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	robot, ok := f.robots[id]
	if !ok {
		return backend.Robot{}, backend.ErrRobotNotFound
	}
	return robot, nil
}

func (f *Fake) DeleteRobot(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.robots[id]; !ok {
		return backend.ErrRobotNotFound
	}
	delete(f.robots, id)
	return nil
}

func (f *Fake) CleanupRobots(_ context.Context, now time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := len(f.robots)
	maps.DeleteFunc(f.robots, func(_ string, robot backend.Robot) bool {
		return !robot.Expiry.IsZero() && robot.Expiry.Before(now)
	})
	return before - len(f.robots), nil
}

func (f *Fake) Ping(context.Context) error {
	return nil
}

// Permissions are the config entries that [Fake.ParsePermissions] parsed.
type Permissions []string

func (p Permissions) IsZero() bool {
	return len(p) == 0
}

func (p Permissions) LogValue() slog.Value {
	return slog.AnyValue([]string(p))
}
