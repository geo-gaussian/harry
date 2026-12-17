package host

import (
	"context"
	"fmt"
)

func withDefaultPaths(options SetupOptions) SetupOptions {
	if options.PFConfPath == "" {
		options.PFConfPath = DefaultPFConfPath
	}
	if options.DevfsRulesPath == "" {
		options.DevfsRulesPath = DevfsRulesPath
	}
	return options
}

func (s *Setup) confirm(ctx context.Context, options SetupOptions, report Report) error {
	if options.Yes {
		return nil
	}
	if !s.confirmer.IsTerminal() {
		return fmt.Errorf("%w: pass -y/--yes to run non-interactively", ErrConfirmationRequired)
	}
	ok, err := s.confirmer.Confirm(ctx, report.Checks, report.Changes, report.Warnings)
	if err != nil {
		return err
	}
	if !ok {
		return ErrDeclined
	}
	return nil
}
