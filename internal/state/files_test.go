package state

import (
	"errors"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func TestJailsFileValidate(t *testing.T) {
	duplicateID := validJail()
	duplicateName := validJail()
	duplicateName.ID = "bbbbbbbbbb"
	invalidState := validJail()
	invalidState.State = jail.State("unknown")
	invalidRuntime := validJail()
	invalidRuntime.RuntimeMode = jail.RuntimeMode("unknown")
	invalidNetwork := validJail()
	invalidNetwork.NetworkMode = jail.NetworkMode("unknown")
	invalidName := validJail()
	invalidName.Name = "-leading-dash"

	cases := []struct {
		name string
		file JailsFile
		want error
	}{
		{name: "valid", file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{validJail()}}},
		{name: "empty", file: JailsFile{SchemaVersion: 1}},
		{name: "newer schema", file: JailsFile{SchemaVersion: 2}, want: ErrSchemaTooNew},
		{name: "missing schema", file: JailsFile{SchemaVersion: 0}, want: ErrStateCorrupt},
		{name: "invalid id", file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{{ID: "x"}}}, want: ErrStateCorrupt},
		{name: "invalid name", file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{invalidName}}, want: ErrStateCorrupt},
		{
			name: "duplicate id",
			file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{validJail(), duplicateID}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate name",
			file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{validJail(), duplicateName}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown state",
			file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{invalidState}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown runtime mode",
			file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{invalidRuntime}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown network mode",
			file: JailsFile{SchemaVersion: 1, Jails: []jail.Jail{invalidNetwork}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/jails.json")
			if testCase.want == nil {
				if err != nil {
					t.Fatalf("validate error: %v", err)
				}
				return
			}
			if !errors.Is(err, testCase.want) {
				t.Fatalf("validate error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestImagesFileValidate(t *testing.T) {
	cases := []struct {
		name string
		file ImagesFile
		want error
	}{
		{
			name: "valid",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{{Identity: "freebsd:14.5-RELEASE@sha256:0000"}}},
		},
		{name: "empty", file: ImagesFile{SchemaVersion: 1}},
		{name: "newer schema", file: ImagesFile{SchemaVersion: 3}, want: ErrSchemaTooNew},
		{
			name: "missing identity",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{{}}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate identity",
			file: ImagesFile{SchemaVersion: 1, Images: []jail.Image{
				{Identity: "freebsd:14.5-RELEASE@sha256:0000"},
				{Identity: "freebsd:14.5-RELEASE@sha256:0000"},
			}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/images.json")
			if testCase.want == nil {
				if err != nil {
					t.Fatalf("validate error: %v", err)
				}
				return
			}
			if !errors.Is(err, testCase.want) {
				t.Fatalf("validate error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestPortsFileValidate(t *testing.T) {
	validAddress := AddressAllocation{Address: "10.0.0.2", JailID: "a1b2c3d4e5"}
	validPort := PortAllocation{
		HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80,
		Protocol: "tcp", JailID: "a1b2c3d4e5",
	}

	cases := []struct {
		name string
		file PortsFile
		want error
	}{
		{
			name: "valid",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{validAddress}, Ports: []PortAllocation{validPort}},
		},
		{name: "empty", file: PortsFile{SchemaVersion: 1}},
		{name: "newer schema", file: PortsFile{SchemaVersion: 2}, want: ErrSchemaTooNew},
		{
			name: "invalid address",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{{Address: "nope", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "address without owner",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{{Address: "10.0.0.2"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate address",
			file: PortsFile{SchemaVersion: 1, Addresses: []AddressAllocation{validAddress, validAddress}},
			want: ErrStateCorrupt,
		},
		{
			name: "unknown protocol",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "icmp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "invalid host address",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "nope", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "empty host address",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "IPv6 host address",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "::1", HostPort: 8080, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "host port too low",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 0, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "host port too high",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 65536, JailPort: 80, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "jail port too low",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 0, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "jail port too high",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 65536, Protocol: "tcp", JailID: "a1b2c3d4e5"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "port without owner",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{{HostIP: "0.0.0.0", HostPort: 8080, JailPort: 80, Protocol: "tcp"}}},
			want: ErrStateCorrupt,
		},
		{
			name: "duplicate tuple",
			file: PortsFile{SchemaVersion: 1, Ports: []PortAllocation{validPort, validPort}},
			want: ErrStateCorrupt,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.file.validate("/state/ports.json")
			if testCase.want == nil {
				if err != nil {
					t.Fatalf("validate error: %v", err)
				}
				return
			}
			if !errors.Is(err, testCase.want) {
				t.Fatalf("validate error = %v, want %v", err, testCase.want)
			}
		})
	}
}
