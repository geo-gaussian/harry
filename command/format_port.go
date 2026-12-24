package command

import "github.com/geo-gaussian/harry-potter/internal/format"

func portListColumns() []format.Column {
	return []format.Column{
		{Header: "HOST_IP", Field: "host_ip"},
		{Header: "HOST_PORT", Field: "host_port"},
		{Header: "JAIL_PORT", Field: "jail_port"},
		{Header: "PROTOCOL", Field: "protocol"},
	}
}
