package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

var (
	// ErrServiceRoot reports a non-root helper service invocation.
	ErrServiceRoot = errors.New("helper service requires root")
	// ErrPendingJournals reports unresolved journals blocking startup.
	ErrPendingJournals = errors.New("helper has unresolved journals")
)

type serviceServer interface {
	Serve(context.Context) error
}

// OperationBinder registers typed domain operation handlers on the helper
// dispatcher after helper.info is available.
type OperationBinder func(policy *Policy, state *HelperState, dispatcher *Dispatcher) error

// Service runs the root helper foreground entry point with recovery checks.
type Service struct {
	isRoot         func() bool
	loadPolicy     func(string) (*Policy, error)
	openState      func(string, string, int64) (*HelperState, error)
	newServer      func(*Policy, *HelperState, *Dispatcher) (serviceServer, error)
	bindOperations OperationBinder
}

// WithOperations configures typed operation handlers for the service.
func (s *Service) WithOperations(binder OperationBinder) *Service {
	if s != nil {
		s.bindOperations = binder
	}
	return s
}

// NewService returns the helper foreground service with production seams.
func NewService() *Service {
	return &Service{
		isRoot:     func() bool { return os.Geteuid() == 0 },
		loadPolicy: LoadPolicy, openState: OpenHelperState,
		newServer: func(policy *Policy, state *HelperState, dispatcher *Dispatcher) (serviceServer, error) {
			return NewServer(policy, state, dispatcher)
		},
	}
}

// RunService runs the hidden foreground helper entry point.
func RunService(ctx context.Context, configPath string) error {
	return NewService().Run(ctx, configPath)
}

// Run validates policy and state, rejects unresolved journals and serves until
// ctx cancellation.
func (s *Service) Run(ctx context.Context, configPath string) error {
	if s == nil || s.isRoot == nil || !s.isRoot() {
		return ErrServiceRoot
	}
	if configPath == "" {
		configPath = DefaultPolicyPath
	}
	if _, err := validatePath("policy path", configPath); err != nil {
		return err
	}
	policy, err := s.loadPolicy(configPath)
	if err != nil {
		return err
	}
	if policy == nil || policy.Version != PolicyVersion {
		return errors.New("helper policy is unavailable")
	}
	state, err := s.openState(policy.State.Dir, policy.State.AuditLog, policy.State.MaxAuditBytes)
	if err != nil {
		return err
	}
	pending, err := state.RecoverJournals()
	if err != nil {
		return fmt.Errorf("recovering helper journals: %w", err)
	}
	if len(pending) > 0 {
		ids := make([]string, len(pending))
		for index, journal := range pending {
			ids[index] = journal.ID
		}
		return fmt.Errorf("%w: %s", ErrPendingJournals, strings.Join(ids, ", "))
	}
	dispatcher := NewDispatcher()
	_ = dispatcher.Register("helper.info", helperInfoHandler(policy))
	if s.bindOperations != nil {
		if err := s.bindOperations(policy, state, dispatcher); err != nil {
			return err
		}
	}
	server, err := s.newServer(policy, state, dispatcher)
	if err != nil {
		return err
	}
	if server == nil {
		return errors.New("helper server is unavailable")
	}
	return server.Serve(ctx)
}

func helperInfoHandler(policy *Policy) Handler {
	return HandlerFunc(func(context.Context, PeerIdentity, protocol.Request) (any, error) {
		return struct {
			Protocol      int `json:"protocol"`
			PolicyVersion int `json:"policy_version"`
		}{Protocol: protocol.Version, PolicyVersion: policy.Version}, nil
	})
}
