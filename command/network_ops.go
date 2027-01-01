package command

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/vnet"
	"github.com/spf13/cobra"
)

type networkService interface {
	Create(ctx context.Context, params helper.NetworkCreateParams) (vnet.NetworkRecord, error)
	Inspect(ctx context.Context, refs []string) ([]vnet.NetworkRecord, error)
	List(ctx context.Context) ([]vnet.NetworkRecord, error)
	Remove(ctx context.Context, ref string) (vnet.NetworkRecord, error)
	Prune(ctx context.Context, params helper.NetworkPruneParams) (helper.NetworkPruneResult, error)
}

// networkFactory is a seam so command tests never touch the helper socket.
var networkFactory = func() (networkService, error) {
	client, err := newHelperClient()
	if err != nil {
		return nil, err
	}
	return newLifecycleNetworkClient(client)
}

func runNetworkCreate(invoked *cobra.Command, args []string) error {
	params, err := networkCreateParams(invoked, args)
	if err != nil {
		return err
	}
	service, err := networkFactory()
	if err != nil {
		return err
	}
	record, err := service.Create(invoked.Context(), params)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(invoked.OutOrStdout(), record.Name); err != nil {
		return fmt.Errorf("network create: writing output: %w", err)
	}
	return nil
}
func networkCreateParams(invoked *cobra.Command, args []string) (helper.NetworkCreateParams, error) {
	if len(args) != 1 {
		return helper.NetworkCreateParams{}, fmt.Errorf("network create requires exactly one network name")
	}
	for _, name := range []string{"ipv6", "ingress", "opt", "ipam-opt"} {
		if invoked.Flags().Changed(name) {
			return helper.NetworkCreateParams{}, fmt.Errorf("%w: --%s is not supported", vnet.ErrUnsupportedOption, name)
		}
	}
	if invoked.Flags().Changed("scope") {
		scope, _ := invoked.Flags().GetString("scope")
		if scope != "local" {
			return helper.NetworkCreateParams{}, fmt.Errorf("%w: --scope %q is not local", vnet.ErrUnsupportedOption, scope)
		}
	}
	driver, _ := invoked.Flags().GetString("driver")
	if driver == "" {
		driver = vnet.DriverBridge
	}
	subnet, err := singleNetworkFlag(invoked, "subnet", "10.0.0.0/24")
	if err != nil {
		return helper.NetworkCreateParams{}, err
	}
	gateway, err := singleNetworkFlag(invoked, "gateway", "")
	if err != nil {
		return helper.NetworkCreateParams{}, err
	}
	ipRange, err := singleNetworkFlag(invoked, "ip-range", "")
	if err != nil {
		return helper.NetworkCreateParams{}, err
	}
	if gateway == "" {
		prefix, err := netip.ParsePrefix(subnet)
		if err != nil || !prefix.Addr().Is4() {
			return helper.NetworkCreateParams{}, fmt.Errorf("%w: invalid subnet %q", vnet.ErrInvalidNetwork, subnet)
		}
		gateway = prefix.Masked().Addr().Next().String()
	}
	labelValues, _ := invoked.Flags().GetStringSlice("label")
	labels := make(map[string]string, len(labelValues))
	for _, entry := range labelValues {
		key, value, _ := strings.Cut(entry, "=")
		if entry == "" || key == "" || strings.TrimSpace(entry) != entry ||
			strings.ContainsFunc(entry, unicode.IsControl) {
			return helper.NetworkCreateParams{}, fmt.Errorf("network create: %w: invalid network label %q",
				vnet.ErrInvalidNetwork, entry)
		}
		labels[key] = value
	}
	internal, _ := invoked.Flags().GetBool("internal")
	record := vnet.NetworkRecord{ID: "0000000000", Name: args[0], Driver: driver, Subnet: subnet,
		Gateway: gateway, IPRange: ipRange, Internal: internal, Labels: labels, Bridge: "harry00000000",
		CreatedAt: time.Unix(1, 0).UTC()}
	if err := vnet.ValidateNetwork(record); err != nil {
		return helper.NetworkCreateParams{}, fmt.Errorf("network create: %w", err)
	}
	return helper.NetworkCreateParams{Name: args[0], Driver: driver, Subnet: subnet, Gateway: gateway,
		IPRange: ipRange, Internal: internal, Labels: labels}, nil
}
func singleNetworkFlag(invoked *cobra.Command, name, fallback string) (string, error) {
	if !invoked.Flags().Changed(name) {
		return fallback, nil
	}
	values, _ := invoked.Flags().GetStringSlice(name)
	if len(values) != 1 || values[0] == "" || strings.TrimSpace(values[0]) != values[0] ||
		strings.ContainsFunc(values[0], unicode.IsControl) {
		return "", fmt.Errorf("%w: --%s must be a single non-empty value", vnet.ErrInvalidNetwork, name)
	}
	return values[0], nil
}
func runNetworkList(invoked *cobra.Command, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("network ls does not accept arguments")
	}
	filterValue, _ := invoked.Flags().GetString("filter")
	filter, err := parseNetworkFilter(filterValue)
	if err != nil {
		return err
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	noTrunc, _ := invoked.Flags().GetBool("no-trunc")
	quiet, _ := invoked.Flags().GetBool("quiet")
	service, err := networkFactory()
	if err != nil {
		return err
	}
	records, err := service.List(invoked.Context())
	if err != nil {
		return err
	}
	sorted := append([]vnet.NetworkRecord(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name ||
			(sorted[i].Name == sorted[j].Name && sorted[i].ID < sorted[j].ID)
	})
	outputs := filterNetworkOutputs(networkOutputs(sorted), filter)
	if quiet {
		ids := make([]idOutput, 0, len(outputs))
		values := make([]string, 0, len(outputs))
		for _, output := range outputs {
			id := shortNetworkID(output.ID, noTrunc)
			ids = append(ids, idOutput{ID: id})
			values = append(values, id)
		}
		return renderQuiet(invoked.OutOrStdout(), invoked.Name(), formatValue, values, idColumns(), ids)
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue, networkListColumns(noTrunc), outputs)
}
func runNetworkInspect(invoked *cobra.Command, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("network inspect requires at least one network")
	}
	formatValue, _ := invoked.Flags().GetString("format")
	if err := validateFormatValue(invoked.Name(), formatValue); err != nil {
		return err
	}
	service, err := networkFactory()
	if err != nil {
		return err
	}
	records, err := service.Inspect(invoked.Context(), args)
	if err != nil {
		return err
	}
	return renderStructured(invoked.OutOrStdout(), invoked.Name(), formatValue,
		networkInspectColumns(), networkOutputs(records))
}
