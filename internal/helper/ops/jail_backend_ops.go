package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
)

func (o *jailOperations) Exec(
	ctx context.Context, params helper.JailExecParams,
	stdin io.Reader, stdout, stderr io.Writer,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	result, err := o.jails.ExecStream(ctx, params.Ref, params.Command, stdin, stdout, stderr)
	if err != nil {
		return 0, err
	}
	return result.ExitCode, nil
}

func (o *jailOperations) Top(
	ctx context.Context, ref string, args []string, stdout io.Writer,
) (helper.JailTopResult, error) {
	if err := ctx.Err(); err != nil {
		return helper.JailTopResult{}, err
	}
	command := append([]string{"/bin/ps"}, args...)
	var stderr bytes.Buffer
	result, err := o.jails.ExecStream(ctx, ref, command, nil, stdout, &stderr)
	if err != nil {
		return helper.JailTopResult{}, err
	}
	return helper.JailTopResult{ExitCode: result.ExitCode, Stderr: stderr.String()}, nil
}

func (o *jailOperations) Pause(ctx context.Context, ref string) error {
	return o.setPaused(ctx, ref, true)
}

func (o *jailOperations) Unpause(ctx context.Context, ref string) error {
	return o.setPaused(ctx, ref, false)
}

func (o *jailOperations) setPaused(ctx context.Context, ref string, pause bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	command := []string{"/bin/kill", "-CONT", "-1"}
	verb := "unpausing"
	if pause {
		command = []string{"/bin/kill", "-STOP", "-1"}
		verb = "pausing"
	}
	result, err := o.jails.Exec(ctx, ref, command, false)
	if err != nil {
		return fmt.Errorf("%s jail %s: %w", verb, ref, err)
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(string(result.Stderr))
		if message == "" {
			message = fmt.Sprintf("exit status %d", result.ExitCode)
		}
		return fmt.Errorf("%s jail %s: %s", verb, ref, message)
	}
	return nil
}

func (o *jailOperations) Wait(
	ctx context.Context, params helper.JailWaitParams,
) (helper.JailWaitResult, error) {
	for {
		if err := ctx.Err(); err != nil {
			return helper.JailWaitResult{}, err
		}
		runtimes, err := o.jails.List(ctx)
		if err != nil {
			return helper.JailWaitResult{}, err
		}
		if !hasRuntimeName(runtimes, params.Ref) {
			break
		}
		o.sleep(o.pollInterval)
	}
	mountpoint, err := o.datasetMountpoint(ctx, params.Dataset)
	if err != nil {
		return helper.JailWaitResult{}, err
	}
	data, err := os.ReadFile(filepath.Join(
		mountpoint, strings.TrimPrefix(jail.DefaultExitFile, "/"),
	))
	if err != nil {
		return helper.JailWaitResult{}, protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "jail exit code is unavailable",
		}
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || code < 0 || code > 255 {
		return helper.JailWaitResult{}, protocol.ErrorDetail{
			Code: protocol.CodeNotFound, Message: "jail exit code is unavailable",
		}
	}
	return helper.JailWaitResult{ExitCode: code}, nil
}

func (o *jailOperations) Rename(ctx context.Context, params helper.JailRenameParams) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	oldPath, err := jail.ConfigPath(o.runtimeDir, params.Ref)
	if err != nil {
		return err
	}
	newPath, err := jail.ConfigPath(o.runtimeDir, params.NewName)
	if err != nil {
		return err
	}
	if oldPath == newPath {
		return nil
	}
	runtimes, err := o.jails.List(ctx)
	if err != nil {
		return err
	}
	live := hasRuntimeName(runtimes, params.Ref)
	data, readErr := os.ReadFile(oldPath)
	exists := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("reading jail config %s: %w", oldPath, readErr)
	}
	if exists {
		updated, _ := jail.RenameConfigHeader(data, params.Ref, params.NewName)
		data = updated
	}
	if live {
		if err := o.jails.Rename(ctx, params.Ref, params.NewName); err != nil {
			return err
		}
	}
	if !exists {
		return nil
	}
	configErr := os.WriteFile(newPath, data, 0o600)
	if configErr == nil {
		if err := o.removeFile(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			configErr = err
			_ = o.removeFile(newPath)
		}
	}
	if configErr != nil {
		if live {
			if rollbackErr := o.jails.Rename(ctx, params.NewName, params.Ref); rollbackErr != nil {
				return errors.Join(configErr, rollbackErr)
			}
		}
		return fmt.Errorf("updating jail config %s: %w", newPath, configErr)
	}
	return nil
}
