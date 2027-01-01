package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type stubNetworkService struct {
	createParams         helper.NetworkCreateParams
	pruneParams          helper.NetworkPruneParams
	createRecord         vnet.NetworkRecord
	pruneResult          helper.NetworkPruneResult
	records              []vnet.NetworkRecord
	removed              map[string]vnet.NetworkRecord
	removeErr            map[string]error
	createErr, listErr   error
	inspectErr, pruneErr error
	removeRefs           []string
	pruneCalls           int
}

func (s *stubNetworkService) Create(_ context.Context, p helper.NetworkCreateParams) (vnet.NetworkRecord, error) {
	s.createParams = p
	return s.createRecord, s.createErr
}
func (s *stubNetworkService) Inspect(context.Context, []string) ([]vnet.NetworkRecord, error) {
	return s.records, s.inspectErr
}
func (s *stubNetworkService) List(context.Context) ([]vnet.NetworkRecord, error) {
	return s.records, s.listErr
}
func (s *stubNetworkService) Remove(_ context.Context, ref string) (vnet.NetworkRecord, error) {
	s.removeRefs = append(s.removeRefs, ref)
	return s.removed[ref], s.removeErr[ref]
}
func (s *stubNetworkService) Prune(_ context.Context, p helper.NetworkPruneParams) (helper.NetworkPruneResult, error) {
	s.pruneCalls++
	s.pruneParams = p
	return s.pruneResult, s.pruneErr
}
func netCmd(t *testing.T, command *cobra.Command) *cobra.Command {
	t.Helper()
	command.Flags().VisitAll(func(flag *pflag.Flag) {
		if !flag.Changed {
			return
		}
		if slice, ok := flag.Value.(pflag.SliceValue); ok {
			_ = slice.Replace(nil)
		} else {
			_ = command.Flags().Set(flag.Name, flag.DefValue)
		}
		flag.Changed = false
	})
	command.SetContext(context.Background())
	command.SetIn(strings.NewReader(""))
	command.SetOut(&bytes.Buffer{})
	return command
}
func setNetworkFlags(t *testing.T, command *cobra.Command, values map[string]string) {
	t.Helper()
	for name, value := range values {
		if err := command.Flags().Set(name, value); err != nil {
			t.Fatalf("set --%s=%q: %v", name, value, err)
		}
	}
}
func networkCheck(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
func wantNetworkErr(t *testing.T, err error, want string) {
	t.Helper()
	networkCheck(t, err != nil && (want == "" || strings.Contains(err.Error(), want)), "error = %v, want %q", err, want)
}
func netCall(t *testing.T, run func(*cobra.Command, []string) error, command *cobra.Command,
	args []string, flags map[string]string) error {
	t.Helper()
	command = netCmd(t, command)
	setNetworkFlags(t, command, flags)
	return run(command, args)
}
func netErr(t *testing.T, run func(*cobra.Command, []string) error, command *cobra.Command,
	args []string, flags map[string]string, want string) {
	t.Helper()
	wantNetworkErr(t, netCall(t, run, command, args, flags), want)
}
func netOK(t *testing.T, run func(*cobra.Command, []string) error, command *cobra.Command,
	args []string, flags map[string]string) {
	t.Helper()
	err := netCall(t, run, command, args, flags)
	networkCheck(t, err == nil, "unexpected error: %v", err)
}
func networkFixture() vnet.NetworkRecord {
	created := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	return vnet.NetworkRecord{ID: "abcdef0123", Name: "backend", Driver: vnet.DriverBridge,
		Subnet: "10.60.0.0/24", Gateway: "10.60.0.1", IPRange: "10.60.0.128/25", Internal: true,
		Labels: map[string]string{"role": "backend"}, OwnerUID: 1000, Bridge: "harryabcdef01", CreatedAt: created,
		Memberships: []vnet.NetworkMembership{{ID: "b1b2c3d4e5", NetworkID: "abcdef0123", JailID: "a1b2c3d4e5",
			OwnerUID: 1000, IPAddress: "10.60.0.130", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
			State: vnet.MembershipActive, CreatedAt: created}}}
}
func TestNetworkFactoryAndCreate(t *testing.T) {
	resetLifecycleHelperSeams(t)
	boom := errors.New("boom")
	newHelperClient = func() (*helper.Client, error) { return nil, boom }
	_, err := networkFactory()
	wantNetworkErr(t, err, "boom")
	newHelperClient = func() (*helper.Client, error) { return &helper.Client{}, nil }
	newLifecycleNetworkClient = func(*helper.Client) (*helper.ClientNetwork, error) { return nil, boom }
	_, err = networkFactory()
	wantNetworkErr(t, err, "boom")
	newLifecycleNetworkClient = helper.NewNetworkClient
	clientService, err := networkFactory()
	networkCheck(t, err == nil && clientService != nil, "networkFactory = %v, %v", clientService, err)
	oldFactory := networkFactory
	t.Cleanup(func() { networkFactory = oldFactory })
	service := &stubNetworkService{createRecord: vnet.NetworkRecord{Name: "backend"}}
	networkFactory = func() (networkService, error) { return service, nil }
	command := netCmd(t, networkCreateCommand)
	setNetworkFlags(t, command, map[string]string{"driver": "", "subnet": "10.60.0.0/24", "gateway": "10.60.0.1",
		"ip-range": "10.60.0.128/25", "internal": "true", "label": "role=backend,team=ops", "scope": "local"})
	out := command.OutOrStdout().(*bytes.Buffer)
	err = runNetworkCreate(command, []string{"backend"})
	p := service.createParams
	networkCheck(t, err == nil && out.String() == "backend\n" && p.Name == "backend" &&
		p.Driver == "bridge" && p.Subnet == "10.60.0.0/24" && p.Gateway == "10.60.0.1" &&
		p.IPRange == "10.60.0.128/25" && p.Internal && p.Labels["role"] == "backend" && p.Labels["team"] == "ops",
		"create err=%v out=%q params=%+v", err, out.String(), p)
	netOK(t, runNetworkCreate, networkCreateCommand, []string{"defaults"}, nil)
	networkCheck(t, service.createParams.Subnet == "10.0.0.0/24" && service.createParams.Gateway == "10.0.0.1",
		"default params=%+v", service.createParams)
	for flag, value := range map[string]string{"ipv6": "true", "ingress": "true", "opt": "k=v", "ipam-opt": "k=v"} {
		netErr(t, runNetworkCreate, networkCreateCommand, []string{"a"}, map[string]string{flag: value}, "")
	}
	n := []string{"a"}
	for _, tc := range []struct {
		args  []string
		flags map[string]string
	}{{nil, nil}, {n, map[string]string{"scope": "global"}}, {n, map[string]string{"driver": "host"}},
		{n, map[string]string{"subnet": "bogus"}}, {n, map[string]string{"subnet": "a,b"}},
		{n, map[string]string{"gateway": "a,b"}}, {n, map[string]string{"ip-range": "a,b"}},
		{n, map[string]string{"label": "=value"}}} {
		netErr(t, runNetworkCreate, networkCreateCommand, tc.args, tc.flags, "")
	}
	networkFactory = func() (networkService, error) { return nil, boom }
	netErr(t, runNetworkCreate, networkCreateCommand, []string{"a"}, nil, "boom")
	service.createErr = boom
	networkFactory = func() (networkService, error) { return service, nil }
	netErr(t, runNetworkCreate, networkCreateCommand, []string{"a"}, nil, "boom")
	service.createErr = nil
	command = netCmd(t, networkCreateCommand)
	command.SetOut(failingWriter{})
	wantNetworkErr(t, runNetworkCreate(command, []string{"a"}), "writing")
}
func TestNetworkFiltersAndList(t *testing.T) {
	record := networkOutput(networkFixture())
	all := networkFilter{name: "backend", id: "abcdef0123", driver: "bridge",
		hasLabel: true, labelKey: "role", labelValue: "backend", hasLabelValue: true}
	networkCheck(t, all.matches(record), "all filter did not match")
	for _, filter := range []networkFilter{{name: "other"}, {id: "other"}, {driver: "host"},
		{hasLabel: true, labelKey: "missing"},
		{hasLabel: true, labelKey: "role", labelValue: "db", hasLabelValue: true}} {
		networkCheck(t, !filter.matches(record), "filter %+v matched", filter)
	}
	for _, tc := range []struct {
		value string
		want  networkFilter
	}{{"", networkFilter{}}, {"name=backend", networkFilter{name: "backend"}},
		{"id=abcdef0123", networkFilter{id: "abcdef0123"}}, {"driver=bridge", networkFilter{driver: "bridge"}},
		{"label=role", networkFilter{hasLabel: true, labelKey: "role"}},
		{"label=role=backend", networkFilter{hasLabel: true, labelKey: "role", labelValue: "backend",
			hasLabelValue: true}}} {
		got, err := parseNetworkFilter(tc.value)
		networkCheck(t, err == nil && got == tc.want, "parseNetworkFilter(%q) = %+v, %v", tc.value, got, err)
	}
	for _, value := range []string{" name=x", "name=x\x01", "missing", "=x", "internal=maybe", "label==x", "until=1h"} {
		_, err := parseNetworkFilter(value)
		networkCheck(t, err != nil, "parseNetworkFilter(%q) accepted", value)
	}
	outputs := networkOutputs([]vnet.NetworkRecord{networkFixture(), {ID: "1234567890", Name: "alpha",
		Driver: vnet.DriverBridge, Subnet: "10.50.0.0/24", Gateway: "10.50.0.1", Bridge: "harry12345678"}})
	networkCheck(t, len(outputs) == 2 && outputs[1].Labels != nil && outputs[1].Memberships != nil &&
		len(filterNetworkOutputs(outputs, networkFilter{name: "alpha"})) == 1, "outputs = %+v", outputs)
	oldFactory := networkFactory
	t.Cleanup(func() { networkFactory = oldFactory })
	service := &stubNetworkService{records: []vnet.NetworkRecord{{ID: "abcdef0123456789", Name: "alpha",
		Driver: vnet.DriverBridge, Subnet: "10.50.0.0/24"}, networkFixture()}}
	networkFactory = func() (networkService, error) { return service, nil }
	command := netCmd(t, networkListCommand)
	out := command.OutOrStdout().(*bytes.Buffer)
	err := runNetworkList(command, nil)
	text := out.String()
	networkCheck(t, err == nil && strings.Contains(text, "LABELS") && strings.Index(text, "alpha") <
		strings.Index(text, "backend") && strings.Contains(text, "abcdef012345") && strings.Contains(text, "role=backend"),
		"table err=%v output=%q", err, text)
	command = netCmd(t, networkListCommand)
	setNetworkFlags(t, command, map[string]string{"quiet": "true", "no-trunc": "true"})
	out = command.OutOrStdout().(*bytes.Buffer)
	err = runNetworkList(command, nil)
	networkCheck(t, err == nil && out.String() == "abcdef0123456789\nabcdef0123\n", "quiet=%q err=%v", out.String(), err)
	netOK(t, runNetworkList, networkListCommand, nil, map[string]string{"format": "{{.name}}", "filter": "driver=bridge"})
	netErr(t, runNetworkList, networkListCommand, []string{"extra"}, nil, "")
	netErr(t, runNetworkList, networkListCommand, nil, map[string]string{"filter": "bogus=x"}, "")
	netErr(t, runNetworkList, networkListCommand, nil, map[string]string{"format": "{{"}, "")
	networkFactory = func() (networkService, error) { return nil, errors.New("boom") }
	netErr(t, runNetworkList, networkListCommand, nil, nil, "boom")
	service.listErr = errors.New("list")
	networkFactory = func() (networkService, error) { return service, nil }
	netErr(t, runNetworkList, networkListCommand, nil, nil, "list")
	service.listErr = nil
	command = netCmd(t, networkListCommand)
	command.SetOut(failingWriter{})
	wantNetworkErr(t, runNetworkList(command, nil), "writing")
}
func TestNetworkInspectAndRemove(t *testing.T) {
	oldFactory := networkFactory
	t.Cleanup(func() { networkFactory = oldFactory })
	service := &stubNetworkService{records: []vnet.NetworkRecord{networkFixture(), {ID: "1234567890",
		Name: "empty", Driver: vnet.DriverBridge, Subnet: "10.50.0.0/24", Gateway: "10.50.0.1"}}}
	networkFactory = func() (networkService, error) { return service, nil }
	command := netCmd(t, networkInspectCommand)
	out := command.OutOrStdout().(*bytes.Buffer)
	err := runNetworkInspect(command, []string{"backend", "empty"})
	text := out.String()
	networkCheck(t, err == nil && strings.Contains(text, "MEMBERSHIPS") &&
		strings.Contains(text, "a1b2c3d4e5=10.60.0.130"), "inspect err=%v output=%q", err, text)
	netOK(t, runNetworkInspect, networkInspectCommand, []string{"backend"}, map[string]string{"format": "json"})
	netErr(t, runNetworkInspect, networkInspectCommand, nil, nil, "")
	netErr(t, runNetworkInspect, networkInspectCommand, []string{"backend"}, map[string]string{"format": "{{"}, "")
	networkFactory = func() (networkService, error) { return nil, errors.New("boom") }
	netErr(t, runNetworkInspect, networkInspectCommand, []string{"backend"}, nil, "boom")
	service.inspectErr = errors.New("inspect")
	networkFactory = func() (networkService, error) { return service, nil }
	netErr(t, runNetworkInspect, networkInspectCommand, []string{"backend"}, nil, "inspect")
	service.removeErr = map[string]error{"missing": errors.New("not found")}
	service.removed = map[string]vnet.NetworkRecord{"app": {Name: "app"}, "db": {Name: "db"}}
	command = netCmd(t, networkRemoveCommand)
	out = command.OutOrStdout().(*bytes.Buffer)
	err = runNetworkRemove(command, []string{"app", "missing", "db"})
	networkCheck(t, err != nil && strings.Contains(err.Error(), "missing") && out.String() == "app\ndb\n" &&
		len(service.removeRefs) == 3, "remove err=%v out=%q refs=%v", err, out.String(), service.removeRefs)
	netErr(t, runNetworkRemove, networkRemoveCommand, nil, nil, "")
	command = netCmd(t, networkRemoveCommand)
	command.SetOut(failingWriter{})
	wantNetworkErr(t, runNetworkRemove(command, []string{"app"}), "writing")
	networkFactory = func() (networkService, error) { return nil, errors.New("boom") }
	netErr(t, runNetworkRemove, networkRemoveCommand, []string{"app"}, nil, "boom")
}
func TestNetworkPrune(t *testing.T) {
	oldFactory, oldTerminal := networkFactory, stdinIsTerminal
	t.Cleanup(func() { networkFactory, stdinIsTerminal = oldFactory, oldTerminal })
	boom := errors.New("boom")
	for _, value := range []string{" label=x", "label=x\x01", "until=1h", "label", "=x", "label=",
		"label= key=x", "label=" + strings.Repeat("a", 65), "label=k=" + strings.Repeat("a", 257)} {
		_, err := parseNetworkPruneFilter(value)
		networkCheck(t, err != nil, "parseNetworkPruneFilter(%q) accepted", value)
	}
	fs, err := parseNetworkPruneFilter("label=role=backend")
	networkCheck(t, err == nil && len(fs) == 1 && fs[0].Key == "role" && fs[0].HasValue, "filter=%+v", fs)
	records := []vnet.NetworkRecord{{Name: "harry"}, {Name: "busy", Memberships: []vnet.NetworkMembership{{ID: "x"}}},
		{Name: "app", Labels: map[string]string{"role": "backend"}}, {Name: "db", Labels: map[string]string{"role": "db"}}}
	targets := networkPruneTargets(records, fs)
	networkCheck(t, len(targets) == 1 && targets[0].Name == "app", "targets=%+v", targets)
	service := &stubNetworkService{records: records, pruneErr: boom, pruneResult: helper.NetworkPruneResult{
		Removed: []vnet.NetworkRecord{{Name: "app"}}, Failed: []string{"db"}}}
	networkFactory = func() (networkService, error) { return service, nil }
	command := netCmd(t, networkPruneCommand)
	setNetworkFlags(t, command, map[string]string{"force": "true", "filter": "label=role=backend"})
	out := command.OutOrStdout().(*bytes.Buffer)
	err = runNetworkPrune(command, nil)
	networkCheck(t, err != nil && strings.Contains(err.Error(), "db") && errors.Is(err, boom) &&
		out.String() == "app\n" && service.pruneCalls == 1 && len(service.pruneParams.Labels) == 1,
		"force prune err=%v out=%q params=%+v", err, out.String(), service.pruneParams)
	service.pruneErr, service.pruneResult = nil, helper.NetworkPruneResult{Removed: []vnet.NetworkRecord{{Name: "app"}}}
	command = netCmd(t, networkPruneCommand)
	setNetworkFlags(t, command, map[string]string{"force": "true"})
	command.SetOut(failingWriter{})
	wantNetworkErr(t, runNetworkPrune(command, nil), "writing")
	netErr(t, runNetworkPrune, networkPruneCommand, []string{"extra"}, nil, "")
	netErr(t, runNetworkPrune, networkPruneCommand, nil, map[string]string{"filter": "until=1h"}, "")
	networkFactory = func() (networkService, error) { return nil, boom }
	netErr(t, runNetworkPrune, networkPruneCommand, nil, map[string]string{"force": "true"}, "boom")
	networkFactory = func() (networkService, error) { return service, nil }
	stdinIsTerminal = func() bool { return false }
	netErr(t, runNetworkPrune, networkPruneCommand, nil, nil, "--force")
	stdinIsTerminal = func() bool { return true }
	service = &stubNetworkService{records: []vnet.NetworkRecord{{Name: "harry"}}}
	networkFactory = func() (networkService, error) { return service, nil }
	command = netCmd(t, networkPruneCommand)
	command.SetIn(strings.NewReader("yes\n"))
	err = runNetworkPrune(command, nil)
	networkCheck(t, err == nil && service.pruneCalls == 0, "empty interactive: %v", err)
	service = &stubNetworkService{records: []vnet.NetworkRecord{{ID: "abcdef0123", Name: "app",
		Labels: map[string]string{"role": "backend"}}}, pruneResult: helper.NetworkPruneResult{
		Removed: []vnet.NetworkRecord{{Name: "app"}}}}
	networkFactory = func() (networkService, error) { return service, nil }
	for _, tc := range []struct {
		input string
		want  int
	}{{"n\n", 0}, {"yes\n", 1}} {
		cmd := netCmd(t, networkPruneCommand)
		setNetworkFlags(t, cmd, map[string]string{"filter": "label=role=backend"})
		cmd.SetIn(strings.NewReader(tc.input))
		err = runNetworkPrune(cmd, nil)
		networkCheck(t, err == nil && service.pruneCalls == tc.want, "interactive err=%v calls=%d", err, service.pruneCalls)
	}
	service.listErr = boom
	command = netCmd(t, networkPruneCommand)
	command.SetIn(strings.NewReader("yes\n"))
	wantNetworkErr(t, runNetworkPrune(command, nil), "boom")
	service.listErr = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	command = netCmd(t, networkPruneCommand)
	command.SetContext(ctx)
	command.SetIn(strings.NewReader("yes\n"))
	wantNetworkErr(t, runNetworkPrune(command, nil), "canceled")
}
