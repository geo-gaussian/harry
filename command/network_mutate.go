package command

import (
	"errors"
	"fmt"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/spf13/cobra"
)

func runNetworkRemove(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("network rm requires at least one network")
	}
	service, err := networkFactory()
	if err != nil {
		return err
	}
	removed := make([]vnet.NetworkRecord, 0, len(args))
	failures := make([]error, 0)
	for _, ref := range args {
		record, err := service.Remove(invoked.Context(), ref)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", ref, err))
			continue
		}
		removed = append(removed, record)
	}
	for _, record := range removed {
		if _, err := fmt.Fprintln(invoked.OutOrStdout(), record.Name); err != nil {
			failures = append(failures, fmt.Errorf("network rm: writing output: %w", err))
			break
		}
	}
	return errors.Join(failures...)
}
func runNetworkPrune(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("network prune does not accept arguments")
	}
	filterValue, _ := invoked.Flags().GetString("filter")
	filters, err := parseNetworkPruneFilter(filterValue)
	if err != nil {
		return err
	}
	force, _ := invoked.Flags().GetBool("force")
	service, err := networkFactory()
	if err != nil {
		return err
	}
	if !force {
		if !stdinIsTerminal() {
			return fmt.Errorf("network prune requires confirmation: pass --force to prune non-interactively")
		}
		records, err := service.List(invoked.Context())
		if err != nil {
			return err
		}
		targets := networkPruneTargets(records, filters)
		if len(targets) == 0 {
			return nil
		}
		confirmed, err := confirmPrune(invoked.Context(), invoked,
			fmt.Sprintf("Remove %d unused network(s)? [y/N]: ", len(targets)))
		if err != nil || !confirmed {
			return err
		}
	}
	report, pruneErr := service.Prune(invoked.Context(), helper.NetworkPruneParams{Labels: filters})
	failures := make([]error, 0, len(report.Failed)+2)
	if pruneErr != nil {
		failures = append(failures, pruneErr)
	}
	for _, name := range report.Failed {
		failures = append(failures, fmt.Errorf("network prune: failed to remove %s", name))
	}
	for _, record := range report.Removed {
		if _, err := fmt.Fprintln(invoked.OutOrStdout(), record.Name); err != nil {
			failures = append(failures, fmt.Errorf("network prune: writing output: %w", err))
			break
		}
	}
	return errors.Join(failures...)
}
