package ops

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type buildNetworkHarness struct {
	registry  *Registry
	framework *Framework
	backend   *fakeBuildJailBackend
	networks  *fakeNetworkBackend
	epairs    *fakeEpairManager
	dir       string
}

func requireBuildTrue(t *testing.T, condition bool, format string, args ...any) {
	t.Helper()
	if !condition {
		t.Fatalf(format, args...)
	}
}

func failBuildUpdate[T any](
	t *testing.T, target *func(context.Context, *Call, func(*T) error) error, failAt int, err error,
) {
	t.Helper()
	old := *target
	calls := 0
	*target = func(ctx context.Context, call *Call, mutate func(*T) error) error {
		calls++
		if calls >= failAt {
			if failAt > 1 {
				_ = old(ctx, call, mutate)
			}
			return err
		}
		return old(ctx, call, mutate)
	}
	t.Cleanup(func() { *target = old })
}

func mustMembershipRuntime(t *testing.T, epairs *fakeEpairManager) *membershipRuntime {
	t.Helper()
	runtime, err := newMembershipRuntime(epairs, &fakeMembershipJail{})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func newBuildNetworkHarness(t *testing.T) *buildNetworkHarness {
	t.Helper()
	framework, _, dir := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	framework.policy.Managed.NetworkCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	framework.policy.Managed.PublishedInterfaces = []string{"em0"}
	framework.policy.Limits.MaxStreamBytes = 1024
	registry, err := NewRegistry(framework)
	if err != nil {
		t.Fatal(err)
	}
	backend := &fakeBuildJailBackend{}
	netBackend := &fakeNetworkBackend{}
	epairs := &fakeEpairManager{}
	handler := &BuildJailHandler{
		backend: backend, memberships: mustMembershipRuntime(t, epairs), networks: netBackend,
	}
	if err := handler.Register(registry); err != nil {
		t.Fatal(err)
	}
	return &buildNetworkHarness{
		registry: registry, framework: framework, backend: backend,
		networks: netBackend, epairs: epairs, dir: dir,
	}
}

func buildJailNetworkParams() helper.BuildRunParams {
	return helper.BuildRunParams{
		WorkingDataset: "tank/harry/build/a1b2c3d4e5", BuildID: "a1b2c3d4e5",
		DevfsRuleset: "4", NetworkCIDR: "10.0.0.0/24",
		Command: []string{"/bin/sh", "-c", "true"},
	}
}

func buildDefaultRuntimeNetwork(id, subnet string) vnet.NetworkRecord {
	prefix, _ := netip.ParsePrefix(subnet)
	return vnet.NetworkRecord{
		ID: id, Name: buildDefaultNetworkName, Driver: vnet.DriverBridge,
		Subnet: subnet, Gateway: prefix.Masked().Addr().Next().String(),
		Bridge: "harry" + id[:8], OwnerUID: 1000, CreatedAt: fixedOpsTime(),
	}
}

func (h *buildNetworkHarness) seedDefault(t *testing.T, network vnet.NetworkRecord) {
	t.Helper()
	if err := h.framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{network},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBuildJailHandlerVNETLifecycleAndDefaultNetwork(t *testing.T) {
	ctx := context.Background()
	h := newBuildNetworkHarness(t)
	h.backend.runResult = helper.BuildRunResult{ExitCode: 5}
	setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
	result, err := jailDispatch(t, h.registry, ctx, 1000, "build.run", buildJailNetworkParams())
	requireBuildTrue(t, err == nil && result.(helper.BuildRunResult).ExitCode == 5,
		"run = %+v, %v", result, err)
	requireBuildTrue(t, len(h.networks.createCalls) == 1, "creates = %+v", h.networks.createCalls)
	created := h.networks.createCalls[0]
	requireBuildTrue(t, created.ID == "1111111111" && created.Name == "harry" &&
		created.Subnet == "10.0.0.0/24" && created.Gateway == "10.0.0.1" &&
		created.Bridge == "harry11111111" && created.OwnerUID == 1000 && !created.Internal,
		"created network = %+v", created)
	requireBuildTrue(t,
		strings.Join(h.epairs.attaches, ",") == "harry11111111|hv33333333a|hv33333333b" &&
			strings.Join(h.epairs.detaches, ",") == "harry11111111|hv33333333a",
		"attaches=%v detaches=%v", h.epairs.attaches, h.epairs.detaches)
	run := h.backend.runParams
	requireBuildTrue(t, run.NetworkMode == jail.NetworkModeVNET &&
		run.NetworkCIDR == "10.0.0.0/24" && len(run.NetworkEndpoints) == 1,
		"backend params = %+v", run)
	endpoint := run.NetworkEndpoints[0]
	requireBuildTrue(t, endpoint.NetworkID == "1111111111" && endpoint.NetworkName == "harry" &&
		endpoint.EpairHost == "hv33333333a" && endpoint.EpairJail == "hv33333333b" &&
		endpoint.IPAddress == "10.0.0.2", "endpoint = %+v", endpoint)
	networks, err := h.framework.State().LoadNetworks()
	requireBuildTrue(t, err == nil && len(networks.Networks) == 1 &&
		len(networks.Networks[0].Memberships) == 0, "networks = %+v, %v", networks, err)
	leases, err := h.framework.State().LoadLeases()
	requireBuildTrue(t, err == nil && len(leases.Addresses) == 0, "leases = %+v, %v", leases, err)
	ownership, err := h.framework.State().LoadOwnership()
	requireBuildTrue(t, err == nil && len(ownership.Records) == 1 &&
		ownership.Records[0].Kind == "network", "ownership = %+v, %v", ownership, err)
}

func TestBuildJailHandlerVNETExistingDefaultNetwork(t *testing.T) {
	ctx := context.Background()
	h := newBuildNetworkHarness(t)
	defaultNetwork := buildDefaultRuntimeNetwork("abcdef0123", "10.50.0.0/24")
	existing := vnet.NetworkMembership{
		ID: "b1b2c3d4e5", NetworkID: defaultNetwork.ID, JailID: "ffffffffff",
		OwnerUID: 2000, IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a",
		EpairJail: "hvb1b2c3d4b", State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}
	defaultNetwork.Memberships = []vnet.NetworkMembership{existing}
	other := buildDefaultRuntimeNetwork("1234567890", "10.60.0.0/24")
	other.Name = "app"
	if err := h.framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{other, defaultNetwork},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.framework.State().SaveLeases(helper.LeasesFile{Addresses: []helper.AddressLease{{
		NetworkID: defaultNetwork.ID, Address: "10.50.0.2", PrefixLen: 24,
		OwnerUID: 2000, ResourceKind: "membership", ResourceID: existing.ID,
		AllocatedAt: fixedOpsTime(),
	}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.framework.State().SaveOwnership(helper.OwnershipFile{Records: []helper.OwnershipRecord{{
		ID: defaultNetwork.ID, Kind: "network", Name: defaultNetwork.Name,
		OwnerUID: 1000, State: "active", CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
	}}}); err != nil {
		t.Fatal(err)
	}
	setNetworkIDs(h.framework, "2222222222", "3333333333")
	params := buildJailNetworkParams()
	params.NetworkCIDR = "10.50.0.0/24"
	_, err := jailDispatch(t, h.registry, ctx, 1000, "build.run", params)
	requireBuildTrue(t, err == nil && len(h.networks.createCalls) == 0 &&
		len(h.backend.runParams.NetworkEndpoints) == 1 &&
		h.backend.runParams.NetworkEndpoints[0].IPAddress == "10.50.0.3" &&
		h.backend.runParams.NetworkEndpoints[0].EpairHost == "hv22222222a",
		"existing network run = %v, %+v", err, h.backend.runParams)
	networks, _ := h.framework.State().LoadNetworks()
	requireBuildTrue(t, len(networks.Networks) == 2 &&
		len(networks.Networks[1].Memberships) == 1 &&
		networks.Networks[1].Memberships[0].ID == existing.ID,
		"networks after cleanup = %+v", networks.Networks)
	leases, _ := h.framework.State().LoadLeases()
	requireBuildTrue(t, len(leases.Addresses) == 1 && leases.Addresses[0].ResourceID == existing.ID,
		"leases after cleanup = %+v", leases.Addresses)
	ownership, _ := h.framework.State().LoadOwnership()
	requireBuildTrue(t, len(ownership.Records) == 1 && ownership.Records[0].Kind == "network",
		"ownership after cleanup = %+v", ownership.Records)
	_, err = os.Stat(filepath.Join(h.dir, helper.JournalsDirName, "3333333333.json"))
	requireBuildTrue(t, os.IsNotExist(err), "journal remained: %v", err)
	// Existing default network can be used without a host network backend.
	h = newBuildNetworkHarness(t)
	h.networks = nil
	handler := &BuildJailHandler{backend: h.backend, memberships: mustMembershipRuntime(t, h.epairs)}
	h.registry, _ = NewRegistry(h.framework)
	if err := handler.Register(h.registry); err != nil {
		t.Fatal(err)
	}
	h.seedDefault(t, defaultNetwork)
	setNetworkIDs(h.framework, "2222222222", "3333333333")
	_, err = jailDispatch(t, h.registry, ctx, 1000, "build.run", params)
	requireBuildTrue(t, err == nil, "existing network without backend = %v", err)
}

func TestBuildJailHandlerVNETValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	invalidCIDRs := []struct {
		cidr string
		code protocol.ErrorCode
	}{
		{"", protocol.CodeInvalidArgument}, {"not-a-cidr", protocol.CodeInvalidArgument},
		{"10.0.0.1/24", protocol.CodeInvalidArgument}, {"::1/24", protocol.CodeInvalidArgument},
		{"10.0.0.0/7", protocol.CodeInvalidArgument}, {"10.0.0.0/31", protocol.CodeInvalidArgument},
		{"192.168.0.0/24", protocol.CodeUnauthorized},
	}
	for _, tc := range invalidCIDRs {
		h := newBuildNetworkHarness(t)
		setNetworkIDs(h.framework, "1111111111", "2222222222")
		params := buildJailNetworkParams()
		params.NetworkCIDR = tc.cidr
		requireBuildCode(t, h.registry, ctx, "build.run", params, tc.code)
		requireBuildTrue(t, len(h.networks.createCalls) == 0 && len(h.epairs.attaches) == 0 &&
			h.backend.runParams.BuildID == "", "CIDR %q mutated resources", tc.cidr)
	}
	t.Run("internal", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		network := buildDefaultRuntimeNetwork("abcdef0123", "10.50.0.0/24")
		network.Internal = true
		h.seedDefault(t, network)
		params := buildJailNetworkParams()
		params.NetworkCIDR = "10.50.0.0/24"
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInvalidArgument)
		requireBuildTrue(t, len(h.epairs.attaches) == 0 && h.backend.runParams.BuildID == "",
			"internal mutated resources")
	})
	t.Run("unused subnet mismatch recreates default network", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		old := buildDefaultRuntimeNetwork("abcdef0123", "10.50.0.0/24")
		h.seedDefault(t, old)
		if err := h.framework.State().SaveOwnership(helper.OwnershipFile{Records: []helper.OwnershipRecord{{
			ID: old.ID, Kind: "network", Name: old.Name, OwnerUID: 1000, State: "active",
			CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
		}, {
			ID: "b1b2c3d4e5", Kind: "jail", Name: "demo", OwnerUID: 1000, State: "active",
			CreatedAt: fixedOpsTime(), UpdatedAt: fixedOpsTime(),
		}}}); err != nil {
			t.Fatal(err)
		}
		setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
		params := buildJailNetworkParams()
		params.NetworkCIDR = "10.60.0.0/24"
		result, err := jailDispatch(t, h.registry, ctx, 1000, "build.run", params)
		requireBuildTrue(t, err == nil && result.(helper.BuildRunResult).ExitCode == 0,
			"recreated network run = %+v, %v", result, err)
		requireBuildTrue(t, len(h.networks.removeCalls) == 1 &&
			h.networks.removeCalls[0].ID == old.ID &&
			len(h.networks.createCalls) == 1 &&
			h.networks.createCalls[0].Subnet == "10.60.0.0/24",
			"replace calls remove=%+v create=%+v", h.networks.removeCalls, h.networks.createCalls)
		networks, loadErr := h.framework.State().LoadNetworks()
		requireBuildTrue(t, loadErr == nil && len(networks.Networks) == 1 &&
			networks.Networks[0].ID == "1111111111" &&
			networks.Networks[0].Subnet == "10.60.0.0/24",
			"networks after replace = %+v, %v", networks, loadErr)
	})
	t.Run("overlap and missing backend", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		overlap := buildDefaultRuntimeNetwork("abcdef0123", "10.0.0.0/24")
		overlap.Name = "app"
		h.seedDefault(t, overlap)
		setNetworkIDs(h.framework, "1111111111", "2222222222")
		requireBuildCode(t, h.registry, ctx, "build.run",
			buildJailNetworkParams(), protocol.CodeConflict)
		h = newBuildNetworkHarness(t)
		handler := &BuildJailHandler{
			backend: h.backend, memberships: mustMembershipRuntime(t, h.epairs), networks: nil,
		}
		h.registry, _ = NewRegistry(h.framework)
		if err := handler.Register(h.registry); err != nil {
			t.Fatal(err)
		}
		setNetworkIDs(h.framework, "1111111111", "2222222222")
		requireBuildCode(t, h.registry, ctx, "build.run",
			buildJailNetworkParams(), protocol.CodeInternal)
	})
}

func TestBuildJailHandlerVNETPrepareFailures(t *testing.T) {
	ctx := context.Background()
	framework, _, _ := testFramework(t)
	call := &Call{Peer: helper.PeerIdentity{UID: 1000}, Framework: framework}
	if _, err := (&BuildJailHandler{}).ensureDefaultNetwork(ctx, call, "bad"); err == nil {
		t.Fatal("ensureDefaultNetwork accepted invalid CIDR")
	}
	exhausted := buildDefaultRuntimeNetwork("abcdef0123", "10.50.0.0/30")
	exhausted.Memberships = []vnet.NetworkMembership{{
		ID: "b1b2c3d4e5", NetworkID: exhausted.ID, JailID: "ffffffffff", OwnerUID: 1000,
		IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}}
	duplicate := buildDefaultRuntimeNetwork("abcdef0123", "10.0.0.0/24")
	duplicate.Memberships = []vnet.NetworkMembership{{
		ID: "2222222222", NetworkID: duplicate.ID, JailID: "ffffffffff", OwnerUID: 1000,
		IPAddress: "10.0.0.2", EpairHost: "hv22222222a", EpairJail: "hv22222222b",
		State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
	}}
	base := buildDefaultRuntimeNetwork("abcdef0123", "10.0.0.0/24")
	cases := []struct {
		name    string
		seed    vnet.NetworkRecord
		cidr    string
		arrange func(*testing.T, *buildNetworkHarness)
		code    protocol.ErrorCode
	}{
		{"exhausted", exhausted, "10.50.0.0/30", nil, protocol.CodeConflict},
		{"duplicate membership id", duplicate, "", func(_ *testing.T, h *buildNetworkHarness) {
			setNetworkIDs(h.framework, "2222222222", "3333333333")
		}, protocol.CodeInvalidArgument},
		{"corrupt leases", base, "", func(t *testing.T, h *buildNetworkHarness) {
			if err := os.WriteFile(filepath.Join(h.dir, helper.LeasesFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, protocol.CodeInternal},
		{"id failure", base, "", func(_ *testing.T, h *buildNetworkHarness) {
			h.framework.newID = func() (string, error) { return "", errors.New("id") }
		}, protocol.CodeInternal},
		{"invalid membership id", base, "", func(_ *testing.T, h *buildNetworkHarness) {
			setNetworkIDs(h.framework, "bad", "3333333333")
		}, protocol.CodeInvalidArgument},
		{"journal failure", base, "", func(_ *testing.T, h *buildNetworkHarness) {
			setNetworkIDs(h.framework, "2222222222", "bad")
		}, protocol.CodeInternal},
		{"ownership failure", base, "", func(_ *testing.T, h *buildNetworkHarness) {
			setNetworkIDs(h.framework, "2222222222", "3333333333")
			calls := 0
			h.framework.now = func() time.Time {
				calls++
				if calls >= 2 {
					return time.Time{}
				}
				return fixedOpsTime()
			}
		}, protocol.CodeInvalidArgument},
		{"attach failure", base, "", func(_ *testing.T, h *buildNetworkHarness) {
			h.epairs.attachErr = errors.New("attach")
		}, protocol.CodeInternal},
		{"leases failure", base, "", func(t *testing.T, h *buildNetworkHarness) {
			h.epairs.detachErr = errors.New("detach")
			failBuildUpdate(t, &updateBuildLeases, 1, errors.New("leases"))
		}, protocol.CodeInternal},
		{"networks failure", base, "", func(t *testing.T, h *buildNetworkHarness) {
			h.epairs.detachErr = errors.New("detach")
			failBuildUpdate(t, &updateBuildNetworks, 1, errors.New("networks"))
			failBuildUpdate(t, &updateBuildLeases, 2, errors.New("lease release"))
		}, protocol.CodeInternal},
		{"ownership rollback failure", base, "", func(t *testing.T, h *buildNetworkHarness) {
			h.epairs.detachErr = errors.New("detach")
			failBuildUpdate(t, &updateBuildOwnership, 1, errors.New("ownership"))
			failBuildUpdate(t, &updateBuildNetworks, 2, errors.New("network rollback"))
			failBuildUpdate(t, &updateBuildLeases, 2, errors.New("lease rollback"))
		}, protocol.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newBuildNetworkHarness(t)
			h.seedDefault(t, tc.seed)
			setNetworkIDs(h.framework, "2222222222", "3333333333")
			if tc.arrange != nil {
				tc.arrange(t, h)
			}
			params := buildJailNetworkParams()
			if tc.cidr != "" {
				params.NetworkCIDR = tc.cidr
			}
			requireBuildCode(t, h.registry, ctx, "build.run", params, tc.code)
			requireBuildTrue(t, h.backend.runParams.BuildID == "",
				"failure still ran backend: %+v", h.backend.runParams)
		})
	}
}

func TestBuildJailHandlerVNETDefaultNetworkCreationFailures(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		arrange func(*testing.T, *buildNetworkHarness)
	}{
		{"create failure", func(_ *testing.T, h *buildNetworkHarness) {
			h.networks.createErr = errors.New("create")
		}},
		{"journal failure", func(_ *testing.T, h *buildNetworkHarness) {
			setNetworkIDs(h.framework, "1111111111", "bad")
		}},
		{"network save failure", func(t *testing.T, h *buildNetworkHarness) {
			h.networks.removeErr = errors.New("remove")
			failBuildUpdate(t, &updateBuildNetworks, 1, errors.New("save"))
		}},
		{"ownership save failure", func(t *testing.T, h *buildNetworkHarness) {
			h.networks.removeErr = errors.New("remove")
			failBuildUpdate(t, &updateBuildOwnership, 1, errors.New("ownership"))
			failBuildUpdate(t, &updateBuildNetworks, 2, errors.New("revert"))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newBuildNetworkHarness(t)
			setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
			tc.arrange(t, h)
			requireBuildCode(t, h.registry, ctx, "build.run",
				buildJailNetworkParams(), protocol.CodeInternal)
			requireBuildTrue(t, h.backend.runParams.BuildID == "",
				"failed network creation ran backend")
		})
	}
	h := newBuildNetworkHarness(t)
	if err := os.WriteFile(filepath.Join(h.dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireBuildCode(t, h.registry, ctx, "build.run",
		buildJailNetworkParams(), protocol.CodeInternal)
}

func TestBuildJailHandlerVNTCleanupFailuresAndIdempotence(t *testing.T) {
	ctx := context.Background()
	t.Run("cleanup errors", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
		h.epairs.detachErr = errors.New("detach")
		failBuildUpdate(t, &updateBuildLeases, 2, errors.New("release lease"))
		failBuildUpdate(t, &updateBuildNetworks, 3, errors.New("remove membership"))
		failBuildUpdate(t, &updateBuildOwnership, 3, errors.New("remove ownership"))
		_, err := jailDispatch(t, h.registry, ctx, 1000, "build.run", buildJailNetworkParams())
		requireBuildTrue(t, err != nil && strings.Contains(err.Error(), "remove ownership"),
			"cleanup error = %v", err)
	})
	t.Run("missing lease during cleanup", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
		h.backend.onRun = func() {
			if err := h.framework.State().SaveLeases(helper.LeasesFile{}); err != nil {
				t.Fatal(err)
			}
		}
		_, err := jailDispatch(t, h.registry, ctx, 1000, "build.run", buildJailNetworkParams())
		requireBuildTrue(t, err == nil, "cleanup without lease = %v", err)
	})
}

func TestBuildJailHandlerVNTCancellationCleansResources(t *testing.T) {
	h := newBuildNetworkHarness(t)
	setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
	started := make(chan struct{})
	h.backend.runWithContext = func(
		ctx context.Context, params helper.BuildRunParams,
	) (helper.BuildRunResult, error) {
		if params.Stdout != nil {
			_, _ = params.Stdout.Write([]byte("partial"))
		}
		close(started)
		<-ctx.Done()
		return helper.BuildRunResult{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	stream := &fakeImageStream{}
	streamCtx := helper.WithRequestStream(ctx, stream)
	done := make(chan error, 1)
	go func() {
		_, err := jailDispatch(t, h.registry, streamCtx, 1000, "build.run",
			buildJailNetworkParams())
		done <- err
	}()
	<-started
	cancel()
	err := <-done
	requireBuildTrue(t, errors.Is(err, context.Canceled), "cancelled run = %v", err)
	requireBuildTrue(t, len(h.epairs.detaches) == 1,
		"cancelled run detaches = %v", h.epairs.detaches)
	networks, loadErr := h.framework.State().LoadNetworks()
	requireBuildTrue(t, loadErr == nil && len(networks.Networks) == 1 &&
		len(networks.Networks[0].Memberships) == 0, "networks = %+v, %v", networks, loadErr)
	leases, loadErr := h.framework.State().LoadLeases()
	requireBuildTrue(t, loadErr == nil && len(leases.Addresses) == 0,
		"leases = %+v, %v", leases, loadErr)
	requireBuildTrue(t, streamData(stream.frames, protocol.ChannelStdout) == "partial",
		"partial output frames = %+v", stream.frames)
}

func TestBuildJailHandlerVNETStreamCloseFailure(t *testing.T) {
	h := newBuildNetworkHarness(t)
	setNetworkIDs(h.framework, "1111111111", "2222222222", "3333333333", "4444444444")
	stream := &fakeImageStream{sendErr: errors.New("stream close failed"), failAfter: 0}
	streamCtx := helper.WithRequestStream(context.Background(), stream)
	_, err := jailDispatch(t, h.registry, streamCtx, 1000, "build.run", buildJailNetworkParams())
	requireBuildTrue(t, err != nil, "stream close failure was ignored")
	requireBuildTrue(t, len(h.epairs.detaches) == 1,
		"close failure did not clean membership: %v", h.epairs.detaches)
}

func TestBuildJailHandlerVNETDefaultNetworkReplacementErrors(t *testing.T) {
	ctx := context.Background()
	old := buildDefaultRuntimeNetwork("abcdef0123", "10.50.0.0/24")
	params := buildJailNetworkParams()
	params.NetworkCIDR = "10.60.0.0/24"
	t.Run("memberships block replacement", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		busy := old
		busy.Memberships = []vnet.NetworkMembership{{
			ID: "b1b2c3d4e5", NetworkID: busy.ID, JailID: "ffffffffff", OwnerUID: 1000,
			IPAddress: "10.50.0.2", EpairHost: "hvb1b2c3d4a", EpairJail: "hvb1b2c3d4b",
			State: vnet.MembershipActive, CreatedAt: fixedOpsTime(),
		}}
		h.seedDefault(t, busy)
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInvalidArgument)
		requireBuildTrue(t, len(h.networks.removeCalls) == 0, "busy default network was removed")
	})
	t.Run("remove failure", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		h.seedDefault(t, old)
		h.networks.removeErr = errors.New("remove")
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInternal)
	})
	t.Run("missing backend", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		h.seedDefault(t, old)
		handler := &BuildJailHandler{
			backend: h.backend, memberships: mustMembershipRuntime(t, h.epairs),
		}
		h.registry, _ = NewRegistry(h.framework)
		if err := handler.Register(h.registry); err != nil {
			t.Fatal(err)
		}
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInternal)
	})
	t.Run("network state rollback failure", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		h.seedDefault(t, old)
		failBuildUpdate(t, &updateBuildNetworks, 1, errors.New("networks"))
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInternal)
		requireBuildTrue(t, len(h.networks.createCalls) == 1, "old network was not restored")
	})
	t.Run("ownership rollback failure", func(t *testing.T) {
		h := newBuildNetworkHarness(t)
		h.seedDefault(t, old)
		failBuildUpdate(t, &updateBuildOwnership, 1, errors.New("ownership"))
		requireBuildCode(t, h.registry, ctx, "build.run", params, protocol.CodeInternal)
		requireBuildTrue(t, len(h.networks.createCalls) == 1, "old network backend was not restored")
	})
}
