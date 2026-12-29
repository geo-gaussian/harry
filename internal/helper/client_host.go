package helper

import (
	"context"
	"errors"

	"github.com/geo-gaussian/harry/internal/host"
)

// HostProbeResult is the helper host version response.
type HostProbeResult struct {
	InstalledKernel   string   `json:"installed_kernel"`
	RunningKernel     string   `json:"running_kernel"`
	InstalledUserland string   `json:"installed_userland"`
	Machine           string   `json:"machine"`
	Warnings          []string `json:"warnings"`
}

// HostSetupParams is the closed helper host setup request.
type HostSetupParams struct {
	DatasetRoot    string `json:"dataset_root"`
	Loopback       string `json:"loopback"`
	Subnet         string `json:"subnet"`
	DataDir        string `json:"data_dir,omitempty"`
	Anchor         string `json:"anchor,omitempty"`
	PFConfPath     string `json:"pf_conf_path,omitempty"`
	DevfsRulesPath string `json:"devfs_rules_path,omitempty"`
	Force          bool   `json:"force,omitempty"`
}

// HostReport mirrors host.Report in protocol JSON.
type HostReport struct {
	Checks   []string `json:"checks"`
	Changes  []string `json:"changes"`
	Warnings []string `json:"warnings"`
}

// HostClient sends typed host operations to the helper.
type HostClient struct {
	client *Client
}

var _ host.Prober = (*HostClient)(nil)

// NewHostClient returns a helper-backed host client.
func NewHostClient(client *Client) (*HostClient, error) {
	if client == nil {
		return nil, errors.New("host client requires a helper client")
	}
	return &HostClient{client: client}, nil
}

// Probe reads host version evidence through helper host.probe.
func (h *HostClient) Probe(ctx context.Context) (host.Version, error) {
	var result HostProbeResult
	if err := h.client.Call(ctx, CallOptions{Operation: "host.probe", Params: nil}, &result); err != nil {
		return host.Version{}, err
	}
	return host.Version{
		InstalledKernel: result.InstalledKernel, RunningKernel: result.RunningKernel,
		InstalledUserland: result.InstalledUserland, Machine: result.Machine, Warnings: result.Warnings,
	}, nil
}

// PlanSetup returns the helper host setup plan without applying it.
func (h *HostClient) PlanSetup(ctx context.Context, options host.SetupOptions) (host.Report, error) {
	return h.setup(ctx, "host.setup.plan", options)
}

// ApplySetup applies the helper host setup plan.
func (h *HostClient) ApplySetup(ctx context.Context, options host.SetupOptions) (host.Report, error) {
	return h.setup(ctx, "host.setup.apply", options)
}

func (h *HostClient) setup(ctx context.Context, operation string, options host.SetupOptions) (host.Report, error) {
	params := hostSetupParams(options)
	var result HostReport
	if err := h.client.Call(ctx, CallOptions{Operation: operation, Params: params}, &result); err != nil {
		return host.Report{}, err
	}
	return host.Report{Checks: result.Checks, Changes: result.Changes, Warnings: result.Warnings}, nil
}

func hostSetupParams(options host.SetupOptions) HostSetupParams {
	return HostSetupParams{
		DatasetRoot: options.DatasetRoot, Loopback: options.Loopback, Subnet: options.Subnet,
		DataDir: options.DataDir, Anchor: options.Anchor, PFConfPath: options.PFConfPath,
		DevfsRulesPath: options.DevfsRulesPath, Force: options.Force,
	}
}

// HostSetupAdapter implements host.SetupService through the helper client.
type HostSetupAdapter struct {
	client    *HostClient
	confirmer host.Confirmer
}

var _ host.SetupService = (*HostSetupAdapter)(nil)

// NewHostSetupAdapter returns a helper-backed host setup service.
func NewHostSetupAdapter(client *HostClient, confirmer host.Confirmer) (*HostSetupAdapter, error) {
	if client == nil {
		return nil, errors.New("host setup adapter requires a client")
	}
	return &HostSetupAdapter{client: client, confirmer: confirmer}, nil
}

// Setup plans, confirms when required and applies host setup through the helper.
func (a *HostSetupAdapter) Setup(ctx context.Context, options host.SetupOptions) (host.Report, error) {
	report, err := a.client.PlanSetup(ctx, options)
	if err != nil {
		return report, err
	}
	if options.Yes {
		if options.DryRun {
			return report, nil
		}
		return a.client.ApplySetup(ctx, options)
	}
	if a.confirmer == nil || !a.confirmer.IsTerminal() {
		return report, host.ErrConfirmationRequired
	}
	confirmed, err := a.confirmer.Confirm(ctx, report.Checks, report.Changes, report.Warnings)
	if err != nil {
		return report, err
	}
	if !confirmed {
		return report, host.ErrDeclined
	}
	if options.DryRun {
		return report, nil
	}
	return a.client.ApplySetup(ctx, options)
}
