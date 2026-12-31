package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/helper"
	"github.com/geo-gaussian/harry/internal/helper/protocol"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/vnet"
)

func TestValidatePublishedPrimary(t *testing.T) {
	framework, _, dir := testFramework(t)
	call := &Call{Framework: framework}
	if err := validatePublishedPrimary(call, "a1b2c3d4e5", "bad"); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("invalid network id = %v", err)
	}
	if err := validatePublishedPrimary(call, "a1b2c3d4e5", "abcdef0123"); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("missing network = %v", err)
	}
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	other := runtimeNetworkRecord()
	other.ID, other.Name, other.Subnet, other.Gateway = "1234567890", "db", "10.60.0.0/24", "10.60.0.1"
	other.Bridge, other.Memberships = "harry12345678", nil
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{other, runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := validatePublishedPrimary(call, "a1b2c3d4e5", "abcdef0123"); err != nil {
		t.Fatalf("external network = %v", err)
	}
	if err := validatePublishedPrimary(call, "ffffffffff", "abcdef0123"); errorCodeOf(err) !=
		protocol.CodeInvalidArgument {
		t.Fatalf("missing membership = %v", err)
	}
	internal := runtimeNetworkRecord()
	internal.Internal = true
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{internal},
	}); err != nil {
		t.Fatal(err)
	}
	if err := validatePublishedPrimary(call, "a1b2c3d4e5", "abcdef0123"); errorCodeOf(err) !=
		protocol.CodeInvalidArgument || !strings.Contains(err.Error(), "internal") {
		t.Fatalf("internal network = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, helper.NetworksFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validatePublishedPrimary(call, "a1b2c3d4e5", "abcdef0123"); err == nil {
		t.Fatal("corrupt networks accepted")
	}
}

func TestValidateJailStartPublishedPrimary(t *testing.T) {
	framework, _, _ := testFramework(t)
	framework.policy.Managed.Datasets = []string{"tank/harry"}
	framework.policy.Managed.RuntimeDirs = []string{helper.DefaultRuntimeJailDir}
	call := &Call{Framework: framework}
	params := jailStartParams()
	params.NetworkMode = jail.NetworkModeVNET
	params.PublishedPorts = true
	params.PrimaryNetworkID = "abcdef0123"
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{runtimeNetworkRecord()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := validateJailStart(call, params); err != nil {
		t.Fatalf("external published start = %v", err)
	}
	internal := runtimeNetworkRecord()
	internal.Internal = true
	if err := framework.State().SaveNetworks(helper.NetworksFile{
		Networks: []vnet.NetworkRecord{internal},
	}); err != nil {
		t.Fatal(err)
	}
	if err := validateJailStart(call, params); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("internal published start = %v", err)
	}
	params.PublishedPorts = false
	if err := validateJailStart(call, params); err != nil {
		t.Fatalf("internal unpublished start = %v", err)
	}
	params.PublishedPorts, params.PrimaryNetworkID = true, ""
	if err := validateJailStart(call, params); errorCodeOf(err) != protocol.CodeInvalidArgument {
		t.Fatalf("empty primary network id = %v", err)
	}
}
