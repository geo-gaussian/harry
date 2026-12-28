package command

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/volume"
	"github.com/spf13/cobra"
)

func newVolumePruneTestCommand() *cobra.Command {
	command := &cobra.Command{Use: "prune"}
	command.Flags().BoolP("all", "a", false, "")
	command.Flags().String("filter", "", "")
	command.Flags().BoolP("force", "f", false, "")
	return command
}
func resetVolumePrune(t *testing.T) {
	t.Helper()
	resetVolumeAdminFactory(t)
	oldTerminal := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = oldTerminal })
}

func pruneCmdCheck(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

func TestVolumePruneForceOptionsOutputAndErrors(t *testing.T) {
	resetVolumePrune(t)
	stdinIsTerminal = func() bool { return true }
	service := &stubVolumeAdminService{pruned: volume.PruneReport{
		Removed: []jail.Volume{{Name: "alpha"}, {Name: "beta"}}, Failed: []string{"gamma"},
	}}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	command := newVolumePruneTestCommand()
	for key, value := range map[string]string{"all": "true", "filter": "label=env=prod", "force": "true"} {
		_ = command.Flags().Set(key, value)
	}
	out := &bytes.Buffer{}
	command.SetOut(out)
	err := runVolumePrune(command, nil)
	pruneCmdCheck(t, err == nil && out.String() == "alpha\nbeta\n" && service.pruneCalls == 1 &&
		service.pruneOption.All && service.pruneOption.Filter == "label=env=prod" &&
		service.pruneOption.Force && service.pruneOption.Confirm == nil,
		"output=%q options=%+v calls=%d err=%v", out.String(), service.pruneOption, service.pruneCalls, err)
	boom := errors.New("boom")
	service.pruneErr = boom
	command = newVolumePruneTestCommand()
	_ = command.Flags().Set("force", "true")
	command.SetOut(failingWriter{})
	err = runVolumePrune(command, nil)
	pruneCmdCheck(
		t,
		errors.Is(err, boom) && strings.Contains(err.Error(), "writing output"),
		"prune/writer error = %v",
		err,
	)
}

func TestVolumePruneValidationFactoryAndNonInteractive(t *testing.T) {
	resetVolumePrune(t)
	stdinIsTerminal = func() bool { return false }
	calls := 0
	volumeAdminFactory = func() (volumeAdminService, error) {
		calls++
		return &stubVolumeAdminService{}, nil
	}
	err := runVolumePrune(newVolumePruneTestCommand(), []string{"extra"})
	pruneCmdCheck(t, err != nil && calls == 0, "extra args error=%v calls=%d", err, calls)
	boom := errors.New("boom")
	volumeAdminFactory = func() (volumeAdminService, error) { return nil, boom }
	err = runVolumePrune(newVolumePruneTestCommand(), nil)
	pruneCmdCheck(t, errors.Is(err, boom), "factory error = %v", err)
	service := &stubVolumeAdminService{}
	service.pruneHook = func(_ context.Context, options volume.PruneOptions) (volume.PruneReport, error) {
		pruneCmdCheck(t, !options.Interactive && options.Confirm == nil && !options.Force && options.All == false,
			"non-interactive options = %+v", options)
		return volume.PruneReport{}, volume.ErrPruneConfirmationRequired
	}
	volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
	err = runVolumePrune(newVolumePruneTestCommand(), nil)
	pruneCmdCheck(t, errors.Is(err, volume.ErrPruneConfirmationRequired), "confirmation error = %v", err)
}

func TestVolumePruneInteractiveConfirmation(t *testing.T) {
	readErr := errors.New("read")
	cases := []struct {
		name    string
		input   string
		reader  *failingPruneReader
		cancel  bool
		want    bool
		wantErr error
	}{
		{"yes", "yes\n", nil, false, true, nil},
		{"no", "no\n", nil, false, false, nil},
		{"read error", "", &failingPruneReader{err: readErr}, false, false, readErr},
		{"cancelled", "yes\n", nil, true, false, context.Canceled},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			resetVolumePrune(t)
			stdinIsTerminal = func() bool { return true }
			service := &stubVolumeAdminService{}
			service.pruneHook = func(callCtx context.Context, options volume.PruneOptions) (volume.PruneReport, error) {
				pruneCmdCheck(t, !options.Force && options.Confirm != nil, "missing confirmation callback")
				ok, err := options.Confirm(callCtx, []jail.Volume{{Name: "alpha"}})
				pruneCmdCheck(t, (testCase.wantErr != nil && errors.Is(err, testCase.wantErr)) ||
					(testCase.wantErr == nil && err == nil && ok == testCase.want),
					"Confirm = %v, %v; want %v, %v", ok, err, testCase.want, testCase.wantErr)
				if ok {
					return volume.PruneReport{Removed: []jail.Volume{{Name: "alpha"}}}, nil
				}
				return volume.PruneReport{}, err
			}
			volumeAdminFactory = func() (volumeAdminService, error) { return service, nil }
			command := newVolumePruneTestCommand()
			out := &bytes.Buffer{}
			command.SetOut(out)
			ctx := context.Background()
			if testCase.cancel {
				var stop context.CancelFunc
				ctx, stop = context.WithCancel(ctx)
				stop()
			}
			command.SetContext(ctx)
			if testCase.reader != nil {
				command.SetIn(testCase.reader)
			} else {
				command.SetIn(strings.NewReader(testCase.input))
			}
			err := runVolumePrune(command, nil)
			if testCase.wantErr != nil {
				pruneCmdCheck(t, errors.Is(err, testCase.wantErr), "error = %v, want %v", err, testCase.wantErr)
				return
			}
			pruneCmdCheck(t, err == nil && strings.Contains(out.String(), "Remove 1 unused volume(s)? [y/N]: "),
				"err=%v prompt=%q", err, out.String())
		})
	}
}
