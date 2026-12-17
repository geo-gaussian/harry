package command

import (
	"testing"
)

func TestJailShorthandsRegisteredOnRoot(t *testing.T) {
	for _, name := range []string{
		"attach", "commit", "cp", "create", "diff", "events", "exec", "export",
		"kill", "logs", "pause", "port", "ps", "rename", "restart", "rm", "run",
		"start", "stats", "stop", "top", "unpause", "update", "wait",
	} {
		if !hasSubcommand(rootCommand, name) {
			t.Errorf("jail shorthand %q not registered on rootCommand", name)
		}
	}
}

func TestImageShorthandsRegisteredOnRoot(t *testing.T) {
	for _, name := range []string{
		"build", "history", "images", "import", "load", "pull", "push", "rmi", "save", "tag",
	} {
		if !hasSubcommand(rootCommand, name) {
			t.Errorf("image shorthand %q not registered on rootCommand", name)
		}
	}
}

func TestSystemShorthandsRegisteredOnRoot(t *testing.T) {
	for _, name := range []string{"info", "inspect", "login", "logout", "search"} {
		if !hasSubcommand(rootCommand, name) {
			t.Errorf("system shorthand %q not registered on rootCommand", name)
		}
	}
}
