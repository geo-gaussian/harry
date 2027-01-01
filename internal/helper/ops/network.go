package ops

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/network"
	"github.com/geo-gaussian/harry/internal/runner"
	"github.com/geo-gaussian/harry/internal/vnet"
)

// NetworkHandler exposes closed typed managed network operations.
type NetworkHandler struct {
	backend     networkBackend
	memberships *membershipRuntime
}

// NewNetworkHandler returns production network operations rooted in the helper.
func NewNetworkHandler(commandRunner runner.CommandRunner) (*NetworkHandler, error) {
	if commandRunner == nil {
		return nil, errors.New("network handler requires a command runner")
	}
	vnetManager := network.NewVNet(commandRunner)
	memberships, _ := newMembershipRuntime(vnetManager, jail.New(commandRunner))
	return &NetworkHandler{
		backend: &networkOperations{
			vnet:       vnetManager,
			rules:      network.NewPF(commandRunner),
			forwarding: network.NewForwarding(commandRunner),
		},
		memberships: memberships,
	}, nil
}

// Register adds every closed network operation to registry.
func (h *NetworkHandler) Register(registry *Registry) error {
	if h == nil || h.backend == nil {
		return errors.New("network handler is not configured")
	}
	handlers := map[string]Handler{
		"network.connect":    HandlerFunc(h.connect),
		"network.create":     HandlerFunc(h.create),
		"network.disconnect": HandlerFunc(h.disconnect),
		"network.inspect":    HandlerFunc(h.inspect),
		"network.list":       HandlerFunc(h.list),
		"network.prune":      HandlerFunc(h.prune),
		"network.remove":     HandlerFunc(h.remove),
	}
	names := make([]string, 0, len(handlers))
	for name := range handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := registry.Register(name, handlers[name]); err != nil {
			return err
		}
	}
	return nil
}

func (h *NetworkHandler) create(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkCreateParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if h == nil || h.backend == nil {
		return nil, errors.New("network handler is not configured")
	}
	record, ownership, err := buildNetworkRecord(call, params)
	if err != nil {
		return nil, networkOperationError(err)
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		networks, err := call.Framework.State().LoadNetworks()
		if err != nil {
			return nil, networkOperationError(err)
		}
		if params.ReplaceDefault {
			if params.Name != buildDefaultNetworkName {
				return nil, networkOperationError(protocol.ErrorDetail{
					Code:    protocol.CodeInvalidArgument,
					Message: "replace_default requires the default network name",
				})
			}
			for _, existing := range networks.Networks {
				if existing.Name != params.Name {
					continue
				}
				if existing.OwnerUID != call.Peer.UID && call.Peer.UID != 0 {
					return nil, networkOperationError(protocol.ErrorDetail{
						Code:    protocol.CodeNotOwner,
						Message: "network is owned by another operator",
					})
				}
				if existing.Subnet == record.Subnet {
					if existing.Internal {
						return nil, networkOperationError(protocol.ErrorDetail{
							Code:    protocol.CodeInvalidArgument,
							Message: "default network must be external",
						})
					}
					return helper.NetworkResult{Network: existing}, nil
				}
				if len(existing.Memberships) > 0 {
					return nil, networkOperationError(protocol.ErrorDetail{
						Code: protocol.CodeConflict,
						Message: "default network subnet " + existing.Subnet +
							" does not match configured CIDR " + record.Subnet,
					})
				}
				if err := removeUnusedDefaultNetwork(ctx, call, h.backend, existing); err != nil {
					return nil, networkOperationError(err)
				}
				networks.Networks = removeNetworkByID(networks.Networks, existing.ID)
				break
			}
		}
		if err := vnet.ValidateNetworkOverlaps(record, networks.Networks, nil); err != nil {
			return nil, networkOperationError(err)
		}
		journal, err := startNetworkJournal(
			call, "network.create", record.ID, networkSentinels(record),
		)
		if err != nil {
			return nil, networkOperationError(err)
		}
		if err := h.backend.Create(ctx, record, call.Framework.Policy()); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			return nil, networkOperationError(err)
		}
		if err := call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
			file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), record)
			return nil
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			cleanupErr := h.backend.Remove(context.WithoutCancel(ctx), record, call.Framework.Policy())
			return nil, networkOperationError(errors.Join(err, cleanupErr))
		}
		if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
			return AddOwnership(file, ownership)
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			rollbackErr := call.Framework.UpdateNetworks(
				context.WithoutCancel(ctx), func(file *helper.NetworksFile) error {
					file.Networks = removeNetworkByID(file.Networks, record.ID)
					return nil
				})
			cleanupErr := h.backend.Remove(context.WithoutCancel(ctx), record, call.Framework.Policy())
			return nil, networkOperationError(errors.Join(err, rollbackErr, cleanupErr))
		}
		closeNetworkJournal(call, journal, helper.JournalCommitted)
		return helper.NetworkResult{Network: record}, nil
	})
}

func (h *NetworkHandler) inspect(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkInspectParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if len(params.Refs) == 0 {
		return nil, networkOperationError(protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "network inspect requires at least one reference",
		})
	}
	visible, err := visibleNetworks(call)
	if err != nil {
		return nil, networkOperationError(err)
	}
	results := make([]vnet.NetworkRecord, 0, len(params.Refs))
	for _, ref := range params.Refs {
		if ref == "" || strings.TrimSpace(ref) != ref {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeInvalidArgument, Message: "network reference is invalid",
			})
		}
		found := false
		for _, record := range visible {
			if record.ID == ref || record.Name == ref {
				results = append(results, record)
				found = true
				break
			}
		}
		if !found {
			return nil, protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "network not found"}
		}
	}
	return helper.NetworkInspectResult{Networks: results}, nil
}

func (h *NetworkHandler) list(_ context.Context, call *Call) (any, error) {
	var params helper.NetworkListParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	visible, err := visibleNetworks(call)
	if err != nil {
		return nil, networkOperationError(err)
	}
	return helper.NetworkListResult{Networks: visible}, nil
}

func (h *NetworkHandler) remove(ctx context.Context, call *Call) (any, error) {
	var params helper.NetworkRemoveParams
	if err := decodeCallParams(call, &params); err != nil {
		return nil, err
	}
	if params.Ref == "" || strings.TrimSpace(params.Ref) != params.Ref {
		return nil, networkOperationError(protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "network reference is invalid",
		})
	}
	return withNetworkLock(ctx, call, []string{"all"}, func() (any, error) {
		ownership, err := call.Framework.State().LoadOwnership()
		if err != nil {
			return nil, networkOperationError(err)
		}
		recordIndex := findNetworkOwnership(&ownership, params.Ref)
		if recordIndex < 0 {
			return nil, protocol.ErrorDetail{Code: protocol.CodeNotFound, Message: "network not found"}
		}
		record := ownership.Records[recordIndex]
		if err := authorizeOwnerUID(call.Peer, record.OwnerUID); err != nil {
			return nil, networkOperationError(err)
		}
		networks, err := call.Framework.State().LoadNetworks()
		if err != nil {
			return nil, networkOperationError(err)
		}
		networkIndex := findNetworkByID(networks.Networks, record.ID)
		if networkIndex < 0 {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeInternal, Message: "network state is inconsistent",
			})
		}
		target := networks.Networks[networkIndex]
		if target.Name == "harry" {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeConflict, Message: "default network cannot be removed",
			})
		}
		if len(target.Memberships) > 0 {
			return nil, networkOperationError(protocol.ErrorDetail{
				Code: protocol.CodeConflict, Message: "network still has memberships",
			})
		}
		journal, err := startNetworkJournal(
			call, "network.remove", target.ID, networkSentinels(target),
		)
		if err != nil {
			return nil, networkOperationError(err)
		}
		if err := h.backend.Remove(ctx, target, call.Framework.Policy()); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			return nil, networkOperationError(err)
		}
		if err := call.Framework.UpdateNetworks(ctx, func(file *helper.NetworksFile) error {
			file.Networks = removeNetworkByID(file.Networks, target.ID)
			return nil
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			restoreErr := h.backend.Create(context.WithoutCancel(ctx), target, call.Framework.Policy())
			return nil, networkOperationError(errors.Join(err, restoreErr))
		}
		if err := call.Framework.UpdateOwnership(ctx, func(file *helper.OwnershipFile) error {
			return RemoveOwnership(file, call.Peer, "network", target.ID)
		}); err != nil {
			closeNetworkJournal(call, journal, helper.JournalRolledBack)
			revertErr := call.Framework.UpdateNetworks(
				context.WithoutCancel(ctx), func(file *helper.NetworksFile) error {
					file.Networks = append(append([]vnet.NetworkRecord(nil), file.Networks...), target)
					return nil
				})
			restoreErr := h.backend.Create(context.WithoutCancel(ctx), target, call.Framework.Policy())
			return nil, networkOperationError(errors.Join(err, revertErr, restoreErr))
		}
		closeNetworkJournal(call, journal, helper.JournalCommitted)
		return helper.NetworkResult{Network: target}, nil
	})
}

func validatePublishedPrimary(call *Call, jailID, networkID string) error {
	if !jailIDPattern.MatchString(networkID) {
		return invalidBuildArgument("primary network id is invalid")
	}
	file, err := call.Framework.State().LoadNetworks()
	if err != nil {
		return networkOperationError(err)
	}
	for _, record := range file.Networks {
		if record.ID != networkID {
			continue
		}
		for _, membership := range record.Memberships {
			if membership.JailID != jailID || membership.State != vnet.MembershipActive {
				continue
			}
			if record.Internal {
				return invalidBuildArgument("cannot publish ports on internal network " + record.Name)
			}
			return nil
		}
		return invalidBuildArgument("primary network membership not found")
	}
	return invalidBuildArgument("primary network not found")
}

func networkOperationError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := protocol.AsErrorDetail(err); ok {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, vnet.ErrInvalidNetwork), errors.Is(err, vnet.ErrInvalidMembership),
		errors.Is(err, vnet.ErrInvalidLease), errors.Is(err, vnet.ErrUnsupportedOption),
		errors.Is(err, vnet.ErrAddressReserved), errors.Is(err, vnet.ErrAddressInUse),
		errors.Is(err, network.ErrInvalidInterface), errors.Is(err, network.ErrInvalidGateway),
		errors.Is(err, network.ErrInvalidBlock), errors.Is(err, network.ErrPFSyntax):
		return protocol.ErrorDetail{Code: protocol.CodeInvalidArgument, Message: err.Error()}
	case errors.Is(err, vnet.ErrOverlap), errors.Is(err, vnet.ErrDuplicateNetwork),
		errors.Is(err, vnet.ErrAddressExhausted):
		return protocol.ErrorDetail{Code: protocol.CodeConflict, Message: err.Error()}
	case errors.Is(err, vnet.ErrUnmanagedSubnet):
		return protocol.ErrorDetail{Code: protocol.CodeUnauthorized, Message: err.Error()}
	case errors.Is(err, network.ErrPFDisabled):
		return protocol.ErrorDetail{Code: protocol.CodeUnavailable, Message: err.Error()}
	default:
		return protocol.ErrorDetail{Code: protocol.CodeInternal, Message: "network operation failed"}
	}
}
