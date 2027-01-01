package command

import (
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/format"
	"github.com/geo-gaussian/harry/internal/vnet"
)

type networkOutputRecord struct {
	ID          string                   `json:"id"`
	Name        string                   `json:"name"`
	Driver      string                   `json:"driver"`
	Scope       string                   `json:"scope"`
	Subnet      string                   `json:"subnet"`
	Gateway     string                   `json:"gateway"`
	IPRange     string                   `json:"ip_range"`
	Internal    bool                     `json:"internal"`
	IPv6        bool                     `json:"ipv6"`
	Labels      map[string]string        `json:"labels"`
	OwnerUID    uint32                   `json:"owner_uid"`
	Bridge      string                   `json:"bridge"`
	Memberships []vnet.NetworkMembership `json:"memberships"`
	CreatedAt   time.Time                `json:"created_at"`
}

func networkOutput(record vnet.NetworkRecord) networkOutputRecord {
	return networkOutputRecord{ID: record.ID, Name: record.Name, Driver: record.Driver,
		Scope: "local", Subnet: record.Subnet, Gateway: record.Gateway,
		IPRange: record.IPRange, Internal: record.Internal, IPv6: record.IPv6,
		Labels: nonNilMap(record.Labels), OwnerUID: record.OwnerUID, Bridge: record.Bridge,
		Memberships: append([]vnet.NetworkMembership{}, record.Memberships...),
		CreatedAt:   record.CreatedAt}
}
func networkOutputs(records []vnet.NetworkRecord) []networkOutputRecord {
	outputs := make([]networkOutputRecord, 0, len(records))
	for _, record := range records {
		outputs = append(outputs, networkOutput(record))
	}
	return outputs
}
func shortNetworkID(id string, noTrunc bool) string {
	if !noTrunc && len(id) > 12 {
		return id[:12]
	}
	return id
}
func networkListColumns(noTrunc bool) []format.Column {
	return []format.Column{
		{Header: "ID", Field: "id", Format: func(v any) string { return dashCell(shortNetworkID(cellString(v), noTrunc)) }},
		{Header: "NAME", Field: "name"},
		{Header: "DRIVER", Field: "driver", Format: dashCell}, {Header: "SCOPE", Field: "scope", Format: dashCell},
		{Header: "SUBNET", Field: "subnet", Format: dashCell}, {Header: "INTERNAL", Field: "internal", Format: yesNoCell},
		{Header: "LABELS", Field: "labels", Format: mapCell},
	}
}
func networkInspectColumns() []format.Column {
	return []format.Column{
		{Header: "ID", Field: "id"}, {Header: "NAME", Field: "name"},
		{Header: "DRIVER", Field: "driver", Format: dashCell}, {Header: "SCOPE", Field: "scope", Format: dashCell},
		{Header: "SUBNET", Field: "subnet", Format: dashCell}, {Header: "GATEWAY", Field: "gateway", Format: dashCell},
		{Header: "IP RANGE", Field: "ip_range", Format: dashCell},
		{Header: "INTERNAL", Field: "internal", Format: yesNoCell}, {Header: "LABELS", Field: "labels", Format: mapCell},
		{Header: "OWNER", Field: "owner_uid"}, {Header: "BRIDGE", Field: "bridge", Format: dashCell},
		{Header: "MEMBERSHIPS", Field: "memberships", Format: networkMembershipsCell},
		{Header: "CREATED", Field: "created_at", Format: dashCell},
	}
}
func networkMembershipsCell(value any) string {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return "-"
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = joinNonEmpty("=", cellString(cellValue(item, "jail_id")),
			cellString(cellValue(item, "ip_address")))
	}
	return strings.Join(parts, ",")
}
