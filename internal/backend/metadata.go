package backend

import (
	"bytes"
	"time"

	"go.yaml.in/yaml/v3"
)

// RobotMetadata is stored as YAML in the robot account's description,
// as that's the only free-form field that services have in common.
type RobotMetadata struct {
	Description string    `yaml:"desc,omitempty"`
	Expiry      time.Time `yaml:"expiry,omitempty"`
	DeleteToken string    `yaml:"deleteToken,omitempty"`
	ManagedBy   string    `yaml:"managedBy,omitempty"`
}

func (m RobotMetadata) String() string {
	if m == (RobotMetadata{}) {
		return ""
	}
	m.Expiry = m.Expiry.Truncate(time.Second)
	b, _ := yaml.Marshal(m) // can't error
	return string(bytes.TrimSpace(b))
}

// ParseRobotMetadata keeps descriptions that aren't valid YAML as the [RobotMetadata.Description],
// so robot accounts that roboteer didn't create can still be parsed.
func ParseRobotMetadata(desc string) RobotMetadata {
	var metadata RobotMetadata
	if err := yaml.Unmarshal([]byte(desc), &metadata); err != nil {
		metadata.Description = desc
	}
	return metadata
}
