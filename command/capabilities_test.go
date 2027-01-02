package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/lifecycle"
	"github.com/spf13/cobra"
)

func TestCapabilityFlagsRegisteredOnlyForCreateAndRun(t *testing.T) {
	for _, command := range []*cobra.Command{runCommand, jailRunCommand, createCommand, jailCreateCommand} {
		for _, flag := range []string{"cap-add", "cap-drop"} {
			if !hasFlag(command, flag) {
				t.Errorf("--%s is not registered on %s", flag, command.Use)
			}
		}
	}
	for _, command := range []*cobra.Command{
		updateCommand, jailUpdateCommand, startCommand, jailStartCommand,
		restartCommand, jailRestartCommand, stopCommand, jailStopCommand,
	} {
		for _, flag := range []string{"cap-add", "cap-drop"} {
			if hasFlag(command, flag) {
				t.Errorf("--%s must not be registered on %s", flag, command.Use)
			}
		}
	}
}

func TestRunResolvesCapabilityFlags(t *testing.T) {
	for _, command := range []*cobra.Command{runCommand, jailRunCommand} {
		t.Run(command.Use, func(t *testing.T) {
			resetRun(t)
			service := &stubRunService{record: jail.Jail{ID: "a1b2c3d4e5"}}
			runFactory = func() (runService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			command.SetOut(&bytes.Buffer{})
			for name, value := range map[string]string{"detach": "true", "cap-drop": "sysvmsg"} {
				if err := command.Flags().Set(name, value); err != nil {
					t.Fatalf("set %s: %v", name, err)
				}
			}
			for _, value := range []string{" sysvipc , sysvshm ", "sysvsem"} {
				if err := command.Flags().Set("cap-add", value); err != nil {
					t.Fatalf("set cap-add: %v", err)
				}
			}
			if err := runJail(command, []string{"freebsd:14.5-RELEASE"}); err != nil {
				t.Fatalf("runJail error: %v", err)
			}
			want := []jail.Capability{jail.CapabilitySysVSem, jail.CapabilitySysVShm}
			if !sameCapabilities(service.options.Capabilities, want) {
				t.Errorf("Capabilities = %v, want %v", service.options.Capabilities, want)
			}
		})
	}
}

func TestCreateResolvesCapabilityFlags(t *testing.T) {
	for _, command := range []*cobra.Command{createCommand, jailCreateCommand} {
		t.Run(command.Use, func(t *testing.T) {
			resetLifecycle(t)
			service := &stubCreateService{record: jail.Jail{ID: "a1b2c3d4e5", Name: "demo"}}
			createFactory = func() (createService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			command.SetOut(&bytes.Buffer{})
			for name, value := range map[string]string{
				"cap-add":  "sysvshm,sysvsem",
				"cap-drop": " sysvsem ",
			} {
				if err := command.Flags().Set(name, value); err != nil {
					t.Fatalf("set %s: %v", name, err)
				}
			}
			if err := runCreate(command, []string{"freebsd:14.5-RELEASE"}); err != nil {
				t.Fatalf("runCreate error: %v", err)
			}
			want := []jail.Capability{jail.CapabilitySysVShm}
			if !sameCapabilities(service.options.Capabilities, want) {
				t.Errorf("Capabilities = %v, want %v", service.options.Capabilities, want)
			}
		})
	}
}

func TestRunAndCreateRejectInvalidCapabilitiesBeforeMutation(t *testing.T) {
	cases := []struct {
		name  string
		flag  string
		value string
	}{
		{name: "unknown add", flag: "cap-add", value: "ALL"},
		{name: "mixed case", flag: "cap-add", value: "SYSVSHM"},
		{name: "legacy inherit", flag: "cap-add", value: "inherit"},
		{name: "raw parameter", flag: "cap-add", value: "allow.sysvipc"},
		{name: "empty csv token", flag: "cap-add", value: "sysvshm,,sysvsem"},
		{name: "blank drop", flag: "cap-drop", value: " "},
		{name: "unknown drop", flag: "cap-drop", value: "sysvsem,ALL"},
		{name: "empty add value", flag: "cap-add", value: ""},
		{name: "empty drop value", flag: "cap-drop", value: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name+"/run", func(t *testing.T) {
			resetRun(t)
			service := &stubRunService{}
			runFactory = func() (runService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			reconciled := false
			reconcileFactory = func() (reconcileService, error) {
				reconciled = true
				return &stubReconciler{}, nil
			}
			runCommand.SetOut(&bytes.Buffer{})
			if err := runCommand.Flags().Set("detach", "true"); err != nil {
				t.Fatalf("set detach: %v", err)
			}
			if err := runCommand.Flags().Set(testCase.flag, testCase.value); err != nil {
				t.Fatalf("set %s: %v", testCase.flag, err)
			}
			err := runJail(runCommand, []string{"freebsd:14.5-RELEASE"})
			if !errors.Is(err, jail.ErrInvalidCapability) {
				t.Fatalf("runJail error = %v, want ErrInvalidCapability", err)
			}
			if service.calls != 0 || reconciled {
				t.Errorf("invalid capability reached run service: calls=%d reconciled=%v", service.calls, reconciled)
			}
		})
		t.Run(testCase.name+"/create", func(t *testing.T) {
			resetLifecycle(t)
			service := &stubCreateService{}
			createFactory = func() (createService, lifecycle.RunOptions, error) {
				return service, lifecycle.RunOptions{}, nil
			}
			reconciled := false
			reconcileFactory = func() (reconcileService, error) {
				reconciled = true
				return &stubReconciler{}, nil
			}
			createCommand.SetOut(&bytes.Buffer{})
			if err := createCommand.Flags().Set(testCase.flag, testCase.value); err != nil {
				t.Fatalf("set %s: %v", testCase.flag, err)
			}
			err := runCreate(createCommand, []string{"freebsd:14.5-RELEASE"})
			if !errors.Is(err, jail.ErrInvalidCapability) {
				t.Fatalf("runCreate error = %v, want ErrInvalidCapability", err)
			}
			if service.calls != 0 || reconciled {
				t.Errorf("invalid capability reached create service: calls=%d reconciled=%v",
					service.calls, reconciled)
			}
		})
	}
}

func TestInspectExposesDeterministicCapabilities(t *testing.T) {
	resetInspectFactory(t)
	empty := observeJailFixture()
	empty.ID = "bbbbbbbbbb"
	empty.Name = "empty"
	capped := observeJailFixture()
	capped.ID = "cccccccccc"
	capped.Name = "capped"
	capped.Capabilities = []jail.Capability{
		jail.CapabilitySysVShm, jail.CapabilitySysVMsg, jail.CapabilitySysVSem,
	}
	service := &stubInspectService{entries: []inspectEntry{
		{Type: "jail", Name: "empty", Record: jailOutput(empty)},
		{Type: "jail", Name: "capped", Record: jailOutput(capped)},
	}}
	inspectFactory = func() (inspectService, error) { return service, nil }

	jsonCommand := &cobra.Command{Use: "inspect"}
	jsonCommand.Flags().StringP("format", "f", "", "")
	jsonCommand.SetOut(&bytes.Buffer{})
	_ = jsonCommand.Flags().Set("format", "json")
	out := &bytes.Buffer{}
	jsonCommand.SetOut(out)
	if err := runInspect(jsonCommand, []string{"empty", "capped"}); err != nil {
		t.Fatalf("runInspect JSON error: %v", err)
	}
	var decoded []struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || len(decoded) != 2 {
		t.Fatalf("decode inspect JSON = %s, %v", out.String(), err)
	}
	if string(decoded[0].Capabilities) != "[]" {
		t.Errorf("empty capabilities JSON = %s, want []", decoded[0].Capabilities)
	}
	if string(decoded[1].Capabilities) != `["sysvmsg","sysvsem","sysvshm"]` {
		t.Errorf("capped capabilities JSON = %s", decoded[1].Capabilities)
	}

	templateCommand := &cobra.Command{Use: "inspect"}
	templateCommand.Flags().StringP("format", "f", "", "")
	templateOut := &bytes.Buffer{}
	templateCommand.SetOut(templateOut)
	_ = templateCommand.Flags().Set("format", "{{range .capabilities}}{{.}},{{end}}")
	if err := runInspect(templateCommand, []string{"capped"}); err != nil {
		t.Fatalf("runInspect template error: %v", err)
	}
	if templateOut.String() != "sysvmsg,sysvsem,sysvshm,\n" {
		t.Errorf("template capabilities = %q", templateOut.String())
	}

	copied := jailOutput(jail.Jail{Capabilities: []jail.Capability{
		jail.CapabilitySysVShm, jail.CapabilitySysVMsg, jail.CapabilitySysVShm,
	}})
	if !sameCapabilities(copied.Capabilities,
		[]jail.Capability{jail.CapabilitySysVMsg, jail.CapabilitySysVShm}) {
		t.Errorf("deduplicated capabilities = %v", copied.Capabilities)
	}
	minimal := jailOutput(jail.Jail{})
	if minimal.Capabilities == nil || len(minimal.Capabilities) != 0 {
		t.Errorf("minimal capabilities = %#v, want non-nil empty", minimal.Capabilities)
	}
}

func sameCapabilities(got, want []jail.Capability) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range want {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}
