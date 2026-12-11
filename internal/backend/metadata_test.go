package backend

import (
	"reflect"
	"testing"
	"time"
)

func TestRobotMetadataString(t *testing.T) {
	tests := []struct {
		name  string
		input RobotMetadata
		want  string
	}{
		{name: "empty", input: RobotMetadata{}, want: ""},
		{name: "description", input: RobotMetadata{Description: "hello"}, want: "desc: hello"},
		{name: "delete token", input: RobotMetadata{DeleteToken: "foobar"}, want: "deleteToken: foobar"},
		{
			name: "full",
			input: RobotMetadata{
				Description: "hello",
				Expiry:      time.Date(2026, 11, 18, 12, 0, 0, 123_000_000, time.UTC),
				DeleteToken: "heyomayo",
				ManagedBy:   "harbor-roboteer",
			},
			want: "desc: hello\n" +
				"expiry: 2026-11-18T12:00:00Z\n" +
				"deleteToken: heyomayo\n" +
				"managedBy: harbor-roboteer",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.input.String(); got != test.want {
				t.Errorf("wrong result\nwant: %q\ngot:  %q", test.want, got)
			}
		})
	}
}

func TestParseRobotMetadata(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  RobotMetadata
	}{
		{name: "empty", input: "", want: RobotMetadata{}},
		{name: "plain description", input: "hello world!", want: RobotMetadata{Description: "hello world!"}},
		{name: "malformed yaml", input: "desc: [", want: RobotMetadata{Description: "desc: ["}},
		{
			name:  "yaml metadata",
			input: "desc: hello\nexpiry: 2026-11-18T13:00:00Z\ndeleteToken: token\nmanagedBy: roboteer\n",
			want: RobotMetadata{
				Description: "hello",
				Expiry:      time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC),
				DeleteToken: "token",
				ManagedBy:   "roboteer",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ParseRobotMetadata(test.input)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("wrong result\nwant: %#v\ngot:  %#v", test.want, got)
			}
		})
	}
}

func TestRobotMetadataRoundTrip(t *testing.T) {
	input := RobotMetadata{
		Description: "hello: world\nsecond line",
		Expiry:      time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC),
		DeleteToken: "sha256:0123",
		ManagedBy:   "harbor-roboteer",
	}
	got := ParseRobotMetadata(input.String())
	if !reflect.DeepEqual(got, input) {
		t.Errorf("wrong result\nwant: %#v\ngot:  %#v", input, got)
	}
}
