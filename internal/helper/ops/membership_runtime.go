package ops

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type epairManager interface {
	AttachEpair(ctx context.Context, bridge, hostName, jailName string) error
	MoveEpairToJail(ctx context.Context, ifName, jailName string) error
	DetachEpair(ctx context.Context, bridge, hostName string) error
}

type membershipJail interface {
	List(ctx context.Context) ([]jail.Runtime, error)
	Exec(ctx context.Context, ref string, command []string, attached bool) (runner.Result, error)
}

type membershipRuntime struct {
	vnet  epairManager
	jails membershipJail
}

func newMembershipRuntime(vnetManager epairManager, jails membershipJail) (*membershipRuntime, error) {
	if vnetManager == nil || jails == nil {
		return nil, errors.New("membership runtime requires vnet and jail managers")
	}
	return &membershipRuntime{vnet: vnetManager, jails: jails}, nil
}

type attachedMembership struct {
	network    vnet.NetworkRecord
	membership vnet.NetworkMembership
}

func loadMembershipNetworks(call *Call) ([]vnet.NetworkRecord, error) {
	if call == nil || call.Framework == nil {
		return nil, errors.New("operation framework is unavailable")
	}
	file, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return nil, err
	}
	return file.Networks, nil
}

func endpointFromMembership(network vnet.NetworkRecord, membership vnet.NetworkMembership) jail.NetworkEndpoint {
	return jail.NetworkEndpoint{
		NetworkID: network.ID, NetworkName: network.Name,
		EpairHost: membership.EpairHost, EpairJail: membership.EpairJail,
		IPAddress: membership.IPAddress, Aliases: append([]string(nil), membership.Aliases...),
	}
}

func (m *membershipRuntime) PrepareStart(
	ctx context.Context, call *Call, jailID string,
) ([]jail.NetworkEndpoint, error) {
	networks, err := loadMembershipNetworks(call)
	if err != nil {
		return nil, err
	}
	var attached []attachedMembership
	var endpoints []jail.NetworkEndpoint
	for _, network := range networks {
		for _, membership := range network.Memberships {
			if membership.JailID != jailID || membership.State != vnet.MembershipActive {
				continue
			}
			if err := m.vnet.AttachEpair(ctx, network.Bridge, membership.EpairHost, membership.EpairJail); err != nil {
				return nil, errors.Join(err, m.detachAttached(context.WithoutCancel(ctx), attached))
			}
			attached = append(attached, attachedMembership{network: network, membership: membership})
			endpoints = append(endpoints, endpointFromMembership(network, membership))
		}
	}
	return endpoints, nil
}

func (m *membershipRuntime) detachAttached(ctx context.Context, attached []attachedMembership) error {
	var failures []error
	for index := len(attached) - 1; index >= 0; index-- {
		item := attached[index]
		if err := m.vnet.DetachEpair(ctx, item.network.Bridge, item.membership.EpairHost); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (m *membershipRuntime) AttachMembership(
	ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	return m.vnet.AttachEpair(ctx, network.Bridge, membership.EpairHost, membership.EpairJail)
}

func (m *membershipRuntime) AttachMembershipToJail(
	ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership,
	jailName string,
) error {
	if err := m.vnet.AttachEpair(ctx, network.Bridge, membership.EpairHost, membership.EpairJail); err != nil {
		return err
	}
	if err := m.vnet.MoveEpairToJail(ctx, membership.EpairJail, jailName); err != nil {
		return errors.Join(err,
			m.vnet.DetachEpair(context.WithoutCancel(ctx), network.Bridge, membership.EpairHost))
	}
	return nil
}

func (m *membershipRuntime) DetachMembership(
	ctx context.Context, network vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	return m.vnet.DetachEpair(ctx, network.Bridge, membership.EpairHost)
}

func (m *membershipRuntime) ConfigureMembership(
	ctx context.Context, call *Call, jailName string,
	network vnet.NetworkRecord, membership vnet.NetworkMembership,
) error {
	return m.Configure(ctx, call, jailName, []jail.NetworkEndpoint{
		endpointFromMembership(network, membership),
	})
}

func (m *membershipRuntime) Configure(
	ctx context.Context, call *Call, jailName string, endpoints []jail.NetworkEndpoint,
) error {
	networks, err := loadMembershipNetworks(call)
	if err != nil {
		return err
	}
	byID := make(map[string]vnet.NetworkRecord, len(networks))
	for _, network := range networks {
		byID[network.ID] = network
	}
	for _, endpoint := range endpoints {
		network, ok := byID[endpoint.NetworkID]
		if !ok {
			return fmt.Errorf("endpoint network %q is not managed", endpoint.NetworkID)
		}
		prefix := netip.MustParsePrefix(network.Subnet)
		cidr := endpoint.IPAddress + "/" + strconv.Itoa(prefix.Bits())
		result, err := m.jails.Exec(ctx, jailName, []string{
			"/sbin/ifconfig", endpoint.EpairJail, "inet", cidr, "up",
		}, false)
		if err != nil {
			return fmt.Errorf("configuring %s for %s: %w", endpoint.EpairJail, jailName, err)
		}
		if result.ExitCode != 0 {
			message := strings.TrimSpace(string(result.Stderr))
			if message == "" {
				message = fmt.Sprintf("exit status %d", result.ExitCode)
			}
			return fmt.Errorf("configuring %s for %s: %s", endpoint.EpairJail, jailName, message)
		}
	}
	return nil
}

func (m *membershipRuntime) DetachJail(ctx context.Context, call *Call, jailID string) error {
	networks, err := loadMembershipNetworks(call)
	if err != nil {
		return err
	}
	var failures []error
	for _, network := range networks {
		for _, membership := range network.Memberships {
			if membership.JailID != jailID {
				continue
			}
			if err := m.vnet.DetachEpair(ctx, network.Bridge, membership.EpairHost); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func (m *membershipRuntime) IsRunning(ctx context.Context, name string) (bool, error) {
	runtimes, err := m.jails.List(ctx)
	if err != nil {
		return false, err
	}
	for _, runtime := range runtimes {
		if runtime.Name == name {
			return true, nil
		}
	}
	return false, nil
}
