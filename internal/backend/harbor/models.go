package harbor

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/RiskIdent/roboteer/v2/internal/backend"
	"github.com/go-openapi/strfmt"
	"github.com/goharbor/go-client/pkg/sdk/v2.0/models"
)

func harborAccess(access Access) []*models.Access {
	size := 0
	for _, actions := range access {
		size += len(actions)
	}
	result := make([]*models.Access, 0, size)
	// Harbor locks database rows in this order, so it must be sorted to avoid deadlock errors in harbor.
	for _, resource := range slices.Sorted(maps.Keys(access)) {
		for _, action := range access[resource] {
			result = append(result, &models.Access{
				Resource: resource,
				Action:   action,
			})
		}
	}
	return result
}

func robotPermissions(p Permissions) []*models.RobotPermission {
	size := len(p.Projects)
	if len(p.AllProjects) > 0 {
		size += 1
	}
	if len(p.System) > 0 {
		size += 1
	}
	permissions := make([]*models.RobotPermission, 0, size)
	if len(p.System) > 0 {
		permissions = append(permissions, &models.RobotPermission{
			Kind:      "system",
			Namespace: "/", // Harbor requires "/" for system permissions
			Access:    harborAccess(p.System),
		})
	}
	if len(p.AllProjects) > 0 {
		permissions = append(permissions, &models.RobotPermission{
			Kind:      "project",
			Namespace: "*",
			Access:    harborAccess(p.AllProjects),
		})
	}
	for _, project := range slices.Sorted(maps.Keys(p.Projects)) {
		permissions = append(permissions, &models.RobotPermission{
			Kind:      "project",
			Namespace: project,
			Access:    harborAccess(p.Projects[project]),
		})
	}
	return permissions
}

func NewRobotFromResponse(resp *models.Robot) backend.Robot {
	return backend.Robot{
		ID:            strconv.FormatInt(resp.ID, 10),
		Name:          resp.Name,
		Secret:        resp.Secret,
		RobotMetadata: parseRobotMetadata(resp.Description, resp.CreationTime, resp.Duration),
	}
}

// parseRobotMetadata falls back to Harbor's own expiry,
// for robot accounts that don't have one in their description.
func parseRobotMetadata(desc string, creationTime strfmt.DateTime, duration *int64) backend.RobotMetadata {
	metadata := backend.ParseRobotMetadata(desc)
	if metadata.Expiry.IsZero() && duration != nil && *duration != -1 {
		metadata.Expiry = time.Time(creationTime).Add(24 * time.Hour * time.Duration(*duration))
	}
	return metadata
}
