package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/runner"
)

type jailManager interface {
	Start(ctx context.Context, params jail.Params) (int, error)
	List(ctx context.Context) ([]jail.Runtime, error)
	Exec(ctx context.Context, ref string, command []string, attached bool) (runner.Result, error)
	ExecStream(
		ctx context.Context, ref string, command []string,
		stdin io.Reader, stdout, stderr io.Writer,
	) (runner.Result, error)
	Stop(ctx context.Context, ref, signal string, timeout time.Duration) error
	Unmount(ctx context.Context, path string) error
	Rename(ctx context.Context, ref, newName string) error
	Remove(ctx context.Context, ref string) error
}

type jailOperations struct {
	datasets     helper.ZFSManager
	jails        jailManager
	runtimeDir   string
	removeFile   func(string) error
	sleep        func(time.Duration)
	pollInterval time.Duration
}

func newJailOperations(
	datasets helper.ZFSManager, jails jailManager, runtimeDir string,
) (*jailOperations, error) {
	if datasets == nil || jails == nil {
		return nil, errors.New("jail operations require dataset and jail managers")
	}
	if runtimeDir == "" || !filepath.IsAbs(runtimeDir) || filepath.Clean(runtimeDir) != runtimeDir {
		return nil, errors.New("jail runtime directory is invalid")
	}
	return &jailOperations{
		datasets: datasets, jails: jails, runtimeDir: runtimeDir,
		removeFile: os.Remove, sleep: time.Sleep, pollInterval: 100 * time.Millisecond,
	}, nil
}

func (o *jailOperations) List(ctx context.Context) ([]jail.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return o.jails.List(ctx)
}

func (o *jailOperations) Start(
	ctx context.Context, params helper.JailStartParams, log *os.File,
) (helper.JailStartResult, error) {
	if err := ctx.Err(); err != nil {
		return helper.JailStartResult{}, err
	}
	configPath, err := jail.ConfigPath(o.runtimeDir, params.Name)
	if err != nil {
		return helper.JailStartResult{}, err
	}
	mountpoint, err := o.datasetMountpoint(ctx, params.Dataset)
	if err != nil {
		return helper.JailStartResult{}, err
	}
	_ = o.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
	mode := params.RuntimeMode
	if mode == "" {
		mode = jail.RuntimeEntryPoint
	}
	launch := jail.LaunchOptions{
		Env: params.Env, WorkDir: params.WorkDir, UserID: params.UserID, GroupID: params.GroupID,
	}
	jailParams := jail.Params{
		ID: params.ID, Name: params.Name, Path: mountpoint, Hostname: params.Hostname,
		IP4Addr: params.Address, NetworkMode: params.NetworkMode, Networks: params.NetworkEndpoints,
		DevfsRuleset: params.DevfsRuleset, Capabilities: params.Capabilities,
		RuntimeMode: mode, Command: params.Command, Env: params.Env, WorkDir: params.WorkDir,
		UserID: params.UserID, GroupID: params.GroupID, Dataset: params.Dataset,
		ConfigPath: configPath, Allow: params.Allow, Attach: params.Attach,
	}
	var script []byte
	if mode == jail.RuntimeEntryPoint {
		if params.Attach {
			script = jail.RenderAttachedScript()
		} else {
			script, err = jail.RenderStartScriptWith(params.Command, launch)
			if err != nil {
				return helper.JailStartResult{}, err
			}
		}
	}
	if _, err := jail.RenderConfig(jailParams); err != nil {
		return helper.JailStartResult{}, err
	}
	if mode == jail.RuntimeEntryPoint {
		if err := jail.WriteStartScript(mountpoint, script); err != nil {
			return helper.JailStartResult{}, err
		}
	}
	if log != nil {
		jailParams.LogWriter = log
	}
	jid, err := o.jails.Start(ctx, jailParams)
	if err != nil {
		cleanupErr := o.removeConfig(configPath)
		return helper.JailStartResult{}, errors.Join(err, cleanupErr)
	}
	return helper.JailStartResult{JID: jid}, nil
}

func (o *jailOperations) Stop(ctx context.Context, params helper.JailStopParams) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := time.Duration(params.TimeoutMS) * time.Millisecond
	if err := o.jails.Stop(ctx, params.Ref, params.Signal, timeout); err != nil {
		return err
	}
	o.cleanupDevfs(ctx, params.Ref)
	return nil
}

func (o *jailOperations) Remove(ctx context.Context, ref string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	configPath, err := jail.ConfigPath(o.runtimeDir, ref)
	if err != nil {
		return err
	}
	mountpoint := configMountpoint(configPath)
	failures := make([]error, 0)
	if err := o.jails.Remove(ctx, ref); err != nil && !errors.Is(err, jail.ErrNotFound) {
		failures = append(failures, fmt.Errorf("removing jail %s: %w", ref, err))
	}
	if mountpoint != "" {
		_ = o.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
	}
	if err := o.removeConfig(configPath); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (o *jailOperations) datasetMountpoint(ctx context.Context, dataset string) (string, error) {
	mounted, err := o.datasets.GetProperty(ctx, dataset, "mounted")
	if err != nil {
		return "", err
	}
	if mounted != "yes" {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeUnavailable, Message: "jail dataset is not mounted",
		}
	}
	mountpoint, err := o.datasets.GetProperty(ctx, dataset, "mountpoint")
	if err != nil {
		return "", err
	}
	if mountpoint == "" || mountpoint == "none" || mountpoint == "legacy" ||
		!filepath.IsAbs(mountpoint) {
		return "", protocol.ErrorDetail{
			Code: protocol.CodeInvalidPath, Message: "jail dataset mountpoint is unusable",
		}
	}
	return filepath.Clean(mountpoint), nil
}

func (o *jailOperations) removeConfig(path string) error {
	err := o.removeFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("removing jail config %s: %w", path, err)
	}
	return nil
}

func (o *jailOperations) cleanupDevfs(ctx context.Context, ref string) {
	configPath, err := jail.ConfigPath(o.runtimeDir, ref)
	if err != nil {
		return
	}
	mountpoint := configMountpoint(configPath)
	if mountpoint != "" {
		_ = o.jails.Unmount(ctx, filepath.Join(mountpoint, "dev"))
	}
}

func configMountpoint(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "path = ") || !strings.HasSuffix(line, ";") {
			continue
		}
		raw := strings.TrimSuffix(strings.TrimPrefix(line, "path = "), ";")
		value, err := strconv.Unquote(raw)
		if err != nil || value == "" || !filepath.IsAbs(value) ||
			filepath.Clean(value) != value || strings.ContainsAny(value, "\x00\n\r") {
			return ""
		}
		return value
	}
	return ""
}

func hasRuntimeName(runtimes []jail.Runtime, name string) bool {
	for _, runtime := range runtimes {
		if runtime.Name == name {
			return true
		}
	}
	return false
}
