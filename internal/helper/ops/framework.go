// Package ops provides the closed typed operation registry and shared helper
// primitives used by privileged domain handlers.
package ops

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

var idRandom io.Reader = rand.Reader

// Framework holds the shared helper state, policy, locks and deterministic
// seams used by domain operation handlers.
type Framework struct {
	state  *helper.HelperState
	policy *helper.Policy
	locks  *Locks
	now    func() time.Time
	newID  func() (string, error)
}

// NewFramework validates the helper state and policy required by operations.
func NewFramework(state *helper.HelperState, policy *helper.Policy) (*Framework, error) {
	if state == nil {
		return nil, errors.New("helper operation framework requires state")
	}
	if policy == nil || policy.Version != helper.PolicyVersion {
		return nil, errors.New("helper operation framework requires a valid policy")
	}
	return &Framework{
		state: state, policy: policy, locks: NewLocks(),
		now:   func() time.Time { return time.Now().UTC() },
		newID: generateID,
	}, nil
}

func generateID() (string, error) {
	var raw [5]byte
	if _, err := io.ReadFull(idRandom, raw[:]); err != nil {
		return "", fmt.Errorf("generating helper resource id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func (f *Framework) State() *helper.HelperState { return f.state }
func (f *Framework) Policy() *helper.Policy     { return f.policy }
func (f *Framework) Locks() *Locks              { return f.locks }
func (f *Framework) Now() time.Time             { return f.now() }
func (f *Framework) NewID() (string, error)     { return f.newID() }

// WithStateLock serialises helper state access and joins mutation and unlock
// errors without hiding either failure.
func (f *Framework) WithStateLock(ctx context.Context, mutate func(*helper.HelperState) error) error {
	if f == nil || f.state == nil {
		return errors.New("helper operation framework is not configured")
	}
	if mutate == nil {
		return errors.New("state mutation callback must not be nil")
	}
	unlock, err := f.state.Lock(ctx)
	if err != nil {
		return err
	}
	mutateErr := mutate(f.state)
	return errors.Join(mutateErr, unlock())
}

// UpdateOwnership loads, mutates and atomically saves ownership state under
// the helper state lock.
func (f *Framework) UpdateOwnership(ctx context.Context, mutate func(*helper.OwnershipFile) error) error {
	if mutate == nil {
		return errors.New("ownership mutation callback must not be nil")
	}
	return f.WithStateLock(ctx, func(state *helper.HelperState) error {
		file, err := state.LoadOwnership()
		if err != nil {
			return err
		}
		if err := mutate(&file); err != nil {
			return err
		}
		return state.SaveOwnership(file)
	})
}

// UpdateLeases loads, mutates and atomically saves lease state under the
// helper state lock.
func (f *Framework) UpdateLeases(ctx context.Context, mutate func(*helper.LeasesFile) error) error {
	if mutate == nil {
		return errors.New("lease mutation callback must not be nil")
	}
	return f.WithStateLock(ctx, func(state *helper.HelperState) error {
		file, err := state.LoadLeases()
		if err != nil {
			return err
		}
		if err := mutate(&file); err != nil {
			return err
		}
		return state.SaveLeases(file)
	})
}

// UpdateNetworks loads, mutates and atomically saves network state under the
// helper state lock.
func (f *Framework) UpdateNetworks(ctx context.Context, mutate func(*helper.NetworksFile) error) error {
	if mutate == nil {
		return errors.New("networks mutation callback must not be nil")
	}
	return f.WithStateLock(ctx, func(state *helper.HelperState) error {
		file, err := state.LoadNetworks()
		if err != nil {
			return err
		}
		if err := mutate(&file); err != nil {
			return err
		}
		return state.SaveNetworks(file)
	})
}

// NewJournal creates a pending operation journal with a generated ID.
func (f *Framework) NewJournal(
	peer helper.PeerIdentity, operation, resourceID string, sentinels helper.JournalSentinels,
) (helper.OperationJournal, error) {
	id, err := f.newID()
	if err != nil {
		return helper.OperationJournal{}, err
	}
	now := f.now()
	journal := helper.OperationJournal{
		ID: id, Operation: operation, OwnerUID: peer.UID, ResourceID: resourceID,
		Phase: helper.JournalPending, Sentinels: sentinels, StartedAt: now, UpdatedAt: now,
	}
	if err := journal.Validate(); err != nil {
		return helper.OperationJournal{}, err
	}
	return journal, nil
}

// AdvanceJournal moves a journal to an applying or terminal phase.
func (f *Framework) AdvanceJournal(
	journal helper.OperationJournal, phase string,
) (helper.OperationJournal, error) {
	if phase != helper.JournalApplying && phase != helper.JournalCommitted &&
		phase != helper.JournalRolledBack {
		return helper.OperationJournal{}, protocol.ErrorDetail{
			Code: protocol.CodeInvalidArgument, Message: "journal phase must be applying, committed or rolled_back",
		}
	}
	journal.Phase, journal.UpdatedAt = phase, f.now()
	if err := journal.Validate(); err != nil {
		return helper.OperationJournal{}, err
	}
	return journal, nil
}
