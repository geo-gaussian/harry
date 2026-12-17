package command

import (
	"strings"
	"testing"
)

func TestCopyCommandUse(t *testing.T) {
	if !strings.HasPrefix(copyCommand.Use, "cp") {
		t.Errorf("copyCommand.Use = %q, want prefix 'cp'", copyCommand.Use)
	}
}

func TestPsCommandUse(t *testing.T) {
	if !strings.HasPrefix(psCommand.Use, "ps") {
		t.Errorf("psCommand.Use = %q, want prefix 'ps'", psCommand.Use)
	}
}

func TestRemoveCommandUse(t *testing.T) {
	if !strings.HasPrefix(removeCommand.Use, "rm") {
		t.Errorf("removeCommand.Use = %q, want prefix 'rm'", removeCommand.Use)
	}
}

func TestRunCommandFlags(t *testing.T) {
	for _, flag := range []string{"detach", "env", "name", "network", "publish", "tty", "interactive",
		"volume", "rm", "memory", "cpus", "hostname", "restart", "user", "workdir", "privileged", "ip",
		"label", "entrypoint", "pull"} {
		if !hasFlag(runCommand, flag) {
			t.Errorf("flag --%s not registered on runCommand", flag)
		}
	}
}

func TestPsCommandFlags(t *testing.T) {
	for _, flag := range []string{"all", "filter", "format", "quiet", "size", "no-trunc", "last", "latest"} {
		if !hasFlag(psCommand, flag) {
			t.Errorf("flag --%s not registered on psCommand", flag)
		}
	}
}

func TestLogsCommandFlags(t *testing.T) {
	for _, flag := range []string{"follow", "tail", "since", "until", "timestamps", "details"} {
		if !hasFlag(logsCommand, flag) {
			t.Errorf("flag --%s not registered on logsCommand", flag)
		}
	}
}

func TestExecCommandFlags(t *testing.T) {
	for _, flag := range []string{"detach", "env", "interactive", "tty", "user", "workdir", "privileged"} {
		if !hasFlag(execCommand, flag) {
			t.Errorf("flag --%s not registered on execCommand", flag)
		}
	}
}

func TestAttachCommandFlags(t *testing.T) {
	for _, flag := range []string{"detach-keys", "no-stdin", "sig-proxy"} {
		if !hasFlag(attachCommand, flag) {
			t.Errorf("flag --%s not registered on attachCommand", flag)
		}
	}
}

func TestStopCommandFlags(t *testing.T) {
	for _, flag := range []string{"signal", "time"} {
		if !hasFlag(stopCommand, flag) {
			t.Errorf("flag --%s not registered on stopCommand", flag)
		}
	}
}

func TestRemoveCommandFlags(t *testing.T) {
	for _, flag := range []string{"force", "volumes"} {
		if !hasFlag(removeCommand, flag) {
			t.Errorf("flag --%s not registered on removeCommand", flag)
		}
	}
}
