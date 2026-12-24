package state

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func TestLogPathValidatesAndBuildsManagedPaths(t *testing.T) {
	got, err := LogPath("/var/log/harry-potter", "a1b2c3d4e5")
	if err != nil {
		t.Fatalf("LogPath error: %v", err)
	}
	if got != "/var/log/harry-potter/logs/a1b2c3d4e5.log" {
		t.Errorf("LogPath = %q", got)
	}
	for _, testCase := range []struct {
		name   string
		logDir string
		id     string
	}{
		{name: "empty dir", logDir: "", id: "a1b2c3d4e5"},
		{name: "relative dir", logDir: "var/log/hp", id: "a1b2c3d4e5"},
		{name: "control dir", logDir: "/var/log/bad\nhp", id: "a1b2c3d4e5"},
		{name: "unclean dir", logDir: "/var/log/../hp", id: "a1b2c3d4e5"},
		{name: "empty id", logDir: "/var/log/hp", id: ""},
		{name: "uppercase id", logDir: "/var/log/hp", id: "A1B2C3D4E5"},
		{name: "short id", logDir: "/var/log/hp", id: "a1b2"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := LogPath(testCase.logDir, testCase.id); !errors.Is(err, ErrInvalidLogPath) {
				t.Fatalf("LogPath error = %v, want ErrInvalidLogPath", err)
			}
		})
	}
}

func TestValidJailLogPathRejectsEscapesAndMismatches(t *testing.T) {
	if !validJailLogPath("a1b2c3d4e5", "") {
		t.Error("empty log path should be valid for legacy records")
	}
	if !validJailLogPath("a1b2c3d4e5", "/var/log/hp/logs/a1b2c3d4e5.log") {
		t.Error("managed log path was rejected")
	}
	for _, path := range []string{
		"relative.log",
		"/var/log/../hp/logs/a1b2c3d4e5.log",
		"/var/log/bad\nhp/logs/a1b2c3d4e5.log",
		"/var/log/hp/logs/bbbbbbbbbb.log",
		"/var/log/hp/other/a1b2c3d4e5.log",
		"/var/log/hp/logs/A1B2C3D4E5.log",
		"/a1b2c3d4e5.log",
	} {
		if validJailLogPath("a1b2c3d4e5", path) {
			t.Errorf("validJailLogPath accepted %q", path)
		}
	}
}

func TestJailsValidationRejectsInvalidLogPath(t *testing.T) {
	record := validJail()
	record.LogPath = "/tmp/escape/a1b2c3d4e5.log"
	file := JailsFile{SchemaVersion: JailsSchemaVersion, Jails: []jail.Jail{record}}
	err := file.validate("/state/jails.json")
	if !errors.Is(err, ErrStateCorrupt) || !strings.Contains(err.Error(), "log path") {
		t.Fatalf("validate error = %v, want log path corruption", err)
	}
	record.LogPath = "/var/log/hp/logs/" + record.ID + ".log"
	file.Jails = []jail.Jail{record}
	if err := file.validate("/state/jails.json"); err != nil {
		t.Fatalf("valid log path rejected: %v", err)
	}
}
