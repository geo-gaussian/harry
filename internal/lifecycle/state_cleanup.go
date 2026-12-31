package lifecycle

import (
	"context"
	"errors"
	"fmt"
)

func (r *Runner) removeState(ctx context.Context, id string) error {
	unlock, err := r.store.Lock(ctx)
	if err != nil {
		return fmt.Errorf("locking state for rollback: %w", err)
	}
	defer func() {
		_ = unlock()
	}()

	jails, err := r.store.LoadJails(ctx)
	if err != nil {
		return fmt.Errorf("loading jails for rollback: %w", err)
	}
	keptJails := jails.Jails[:0]
	for _, record := range jails.Jails {
		if record.ID != id {
			keptJails = append(keptJails, record)
		}
	}
	jails.Jails = keptJails

	ports, err := r.store.LoadPorts(ctx)
	if err != nil {
		return fmt.Errorf("loading allocations for rollback: %w", err)
	}
	keptAddresses := ports.Addresses[:0]
	for _, allocation := range ports.Addresses {
		if allocation.JailID != id {
			keptAddresses = append(keptAddresses, allocation)
		}
	}
	ports.Addresses = keptAddresses
	keptPorts := ports.Ports[:0]
	for _, allocation := range ports.Ports {
		if allocation.JailID != id {
			keptPorts = append(keptPorts, allocation)
		}
	}
	ports.Ports = keptPorts

	var failures []error
	if err := r.store.SaveJails(ctx, jails); err != nil {
		failures = append(failures, fmt.Errorf("removing the jail record: %w", err))
	}
	if err := r.store.SavePorts(ctx, ports); err != nil {
		failures = append(failures, fmt.Errorf("releasing allocations: %w", err))
	}
	return errors.Join(failures...)
}
