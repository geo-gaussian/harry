package helper

import (
	"errors"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/geo-gaussian/harry/internal/jail"
)

func testLookupUser(name string) (uint32, error) {
	ids := map[string]uint32{"alice": 1000, "harry": 4500}
	if id, ok := ids[name]; ok {
		return id, nil
	}
	return 0, errors.New("unknown user")
}
func testLookupGroup(name string) (uint32, error) {
	ids := map[string]uint32{"harry": 4500, "wheel": 0}
	if id, ok := ids[name]; ok {
		return id, nil
	}
	return 0, errors.New("unknown group")
}
func parsePolicyText(text string) (*Policy, error) {
	return parsePolicy([]byte(text), testLookupUser, testLookupGroup)
}
func replaced(old, replacement string) string {
	text := string(DefaultPolicyTemplate())
	if !strings.Contains(text, old) {
		panic("template does not contain " + old)
	}
	return strings.Replace(text, old, replacement, 1)
}
func TestPolicyTemplateAndDefaults(t *testing.T) {
	policy, err := parsePolicyText(string(DefaultPolicyTemplate()))
	if err != nil {
		t.Fatalf("parsePolicy(template) = %v", err)
	}
	want := &Policy{
		Version: 1,
		Socket:  SocketPolicy{Path: DefaultSocketPath, Group: "harry", GroupID: 4500, Mode: 0o660},
		State: StatePolicy{
			Dir:           DefaultStateDir,
			AuditLog:      DefaultStateDir + "/audit.jsonl",
			MaxAuditBytes: DefaultMaxAuditBytes,
		},
		Policy: AccessPolicy{
			AllowedUsers: []string{}, AllowedGroups: []string{"harry"},
			AllowedCapabilities: []jail.Capability{
				jail.CapabilitySysVShm, jail.CapabilitySysVSem, jail.CapabilitySysVMsg,
			},
			AllowedUIDs: map[uint32]struct{}{}, AllowedGIDs: map[uint32]struct{}{4500: {}},
		},
		Managed: ManagedRoots{
			Datasets:    []string{"zroot/harry"},
			HostFiles:   []string{"/etc/pf.conf", "/etc/devfs.rules", "/etc/rc.conf.d/netif"},
			RuntimeDirs: []string{"/var/run/harry", "/var/run/harry/jails"},
			NetworkCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"),
				netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")},
			PublishedInterfaces: []string{"em0"},
		},
		Limits: Limits{
			MaxConnections:    32,
			MaxControlBytes:   65536,
			MaxStreamBytes:    32768,
			UnaryTimeout:      30 * time.Second,
			StreamIdleTimeout: 5 * time.Minute,
		},
	}
	if !reflect.DeepEqual(policy, want) {
		t.Fatalf("default policy = %+v, want %+v", policy, want)
	}
	template := DefaultPolicyTemplate()
	template[0] = 'X'
	if DefaultPolicyTemplate()[0] != 'v' {
		t.Fatal("DefaultPolicyTemplate returned shared storage")
	}
	derived, err := parsePolicyText(replaced("  audit_log: /var/db/potter/audit.jsonl\n", ""))
	if err != nil || derived.State.AuditLog != DefaultStateDir+"/audit.jsonl" {
		t.Fatalf("derived audit log = %+v, %v", derived, err)
	}
	users, err := parsePolicyText(replaced("allowed_users: []", "allowed_users: [alice]"))
	if err != nil {
		t.Fatalf("parsePolicy(users) = %v", err)
	}
	if _, ok := users.Policy.AllowedUIDs[1000]; !ok || users.Policy.AllowedUsers[0] != "alice" {
		t.Fatalf("allowed users = %+v", users.Policy)
	}
	mode, err := parsePolicyText(replaced(`mode: "0660"`, `mode: "0640"`))
	if err != nil || mode.Socket.Mode != 0o640 {
		t.Fatalf("socket mode = %+v, %v", mode, err)
	}
	omitted, err := parsePolicyText(replaced("  allowed_capabilities: [sysvshm, sysvsem, sysvmsg]\n", ""))
	if err != nil || len(omitted.Policy.AllowedCapabilities) != 3 {
		t.Fatalf("omitted allowed capabilities = %+v, %v", omitted.Policy.AllowedCapabilities, err)
	}
	empty, err := parsePolicyText(replaced(
		"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]", "allowed_capabilities: []"))
	if err != nil || len(empty.Policy.AllowedCapabilities) != 0 {
		t.Fatalf("empty allowed capabilities = %+v, %v", empty.Policy.AllowedCapabilities, err)
	}
	subset, err := parsePolicyText(replaced(
		"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]", "allowed_capabilities: [sysvsem, sysvshm]"))
	if err != nil || len(subset.Policy.AllowedCapabilities) != 2 ||
		subset.Policy.AllowedCapabilities[0] != jail.CapabilitySysVSem ||
		subset.Policy.AllowedCapabilities[1] != jail.CapabilitySysVShm {
		t.Fatalf("subset allowed capabilities = %+v, %v", subset.Policy.AllowedCapabilities, err)
	}
}
func TestPolicyValidation(t *testing.T) {
	template := string(DefaultPolicyTemplate())
	cases := map[string]string{
		"malformed":      "version: [",
		"unknown field":  template + "extra: true\n",
		"wrong type":     replaced("max_connections: 32", "max_connections: many"),
		"multiple docs":  template + "\n---\nversion: 1\n",
		"version":        replaced("version: 1", "version: 2"),
		"socket path":    replaced("path: /var/run/harry/potter.sock", "path: relative"),
		"socket group":   replaced("group: harry", `group: ""`),
		"socket unknown": replaced("group: harry", "group: missing"),
		"socket mode":    replaced(`mode: "0660"`, `mode: ""`),
		"socket parse":   replaced(`mode: "0660"`, `mode: "0999"`),
		"socket unsafe":  replaced(`mode: "0660"`, `mode: "0666"`),
		"state dir":      replaced("dir: /var/db/potter", "dir: relative"),
		"audit path":     replaced("audit_log: /var/db/potter/audit.jsonl", "audit_log: relative"),
		"audit outside":  replaced("audit_log: /var/db/potter/audit.jsonl", "audit_log: /var/log/audit.jsonl"),
		"audit size":     replaced("max_audit_bytes: 4194304", "max_audit_bytes: 0"),
		"users invalid":  replaced("allowed_users: []", `allowed_users: [" alice"]`),
		"users unknown":  replaced("allowed_users: []", "allowed_users: [ghost]"),
		"groups invalid": replaced("allowed_groups: [harry]", `allowed_groups: [" harry"]`),
		"groups unknown": replaced("allowed_groups: [harry]", "allowed_groups: [ghost]"),
		"capabilities alias": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [sysvipc]",
		),
		"capabilities duplicate": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [sysvshm, sysvshm]",
		),
		"capabilities unknown": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [ALL]",
		),
		"capabilities mixed case": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [SYSVSHM]",
		),
		"capabilities legacy": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [inherit]",
		),
		"capabilities raw": replaced(
			"allowed_capabilities: [sysvshm, sysvsem, sysvmsg]",
			"allowed_capabilities: [allow.sysvipc]",
		),
		"datasets empty":   replaced("datasets: [zroot/harry]", "datasets: []"),
		"datasets pattern": replaced("datasets: [zroot/harry]", "datasets: [bad name]"),
		"datasets part":    replaced("datasets: [zroot/harry]", "datasets: [zroot/../harry]"),
		"datasets dup":     replaced("datasets: [zroot/harry]", "datasets: [zroot/harry, zroot/harry]"),
		"host files": replaced(
			"host_files: [/etc/pf.conf, /etc/devfs.rules, /etc/rc.conf.d/netif]",
			"host_files: [relative]",
		),
		"runtime dirs": replaced("runtime_dirs: [/var/run/harry, /var/run/harry/jails]", "runtime_dirs: [relative]"),
		"cidrs invalid": replaced(
			"network_cidrs: [10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16]",
			"network_cidrs: [not-a-cidr]",
		),
		"cidrs reserved": replaced(
			"network_cidrs: [10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16]",
			"network_cidrs: [127.0.0.0/8]",
		),
		"interfaces":    replaced("published_interfaces: [em0]", "published_interfaces: [bad name]"),
		"connections":   replaced("max_connections: 32", "max_connections: 0"),
		"control bytes": replaced("max_control_bytes: 65536", "max_control_bytes: 65537"),
		"stream bytes":  replaced("max_stream_bytes: 32768", "max_stream_bytes: 32769"),
		"unary timeout": replaced("unary_timeout: 30s", "unary_timeout: soon"),
		"idle timeout":  replaced("stream_idle_timeout: 5m", "stream_idle_timeout: 0s"),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parsePolicyText(text); err == nil {
				t.Fatal("parsePolicy accepted invalid policy")
			}
		})
	}
}

type fakeFileInfo struct{ os.FileInfo }

func (fakeFileInfo) Sys() any { return nil }

func TestLoadPolicyFileChecks(t *testing.T) {
	dir := t.TempDir()
	valid := writeFile(t, "valid.yaml", 0o600)
	link := filepath.Join(dir, "link.yaml")
	if err := os.Symlink(valid, link); err != nil {
		t.Fatal(err)
	}
	deps := policyDeps{
		lstat: os.Lstat, readFile: func(string) ([]byte, error) { return DefaultPolicyTemplate(), nil },
		ownerUID:   func(os.FileInfo) (uint32, bool) { return 0, true },
		lookupUser: testLookupUser, lookupGroup: testLookupGroup,
	}
	tooBig := make([]byte, MaxPolicyBytes+1)
	cases := []struct {
		name   string
		path   string
		change func(*policyDeps)
	}{
		{"relative", "potter.yaml", nil},
		{"missing", filepath.Join(dir, "missing.yaml"), nil},
		{"symlink", link, nil},
		{"directory", dir, nil},
		{"mode", writeFile(t, "mode.yaml", 0o644), nil},
		{"owner", valid, func(d *policyDeps) { d.ownerUID = func(os.FileInfo) (uint32, bool) { return 1, true } }},
		{"owner type", valid, func(d *policyDeps) { d.ownerUID = func(os.FileInfo) (uint32, bool) { return 0, false } }},
		{
			"read",
			valid,
			func(d *policyDeps) { d.readFile = func(string) ([]byte, error) { return nil, errors.New("read") } },
		},
		{"size", valid, func(d *policyDeps) { d.readFile = func(string) ([]byte, error) { return tooBig, nil } }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := deps
			if tc.change != nil {
				tc.change(&local)
			}
			if _, err := loadPolicy(tc.path, local); err == nil {
				t.Fatal("loadPolicy accepted invalid file")
			}
		})
	}
	if policy, err := loadPolicy(valid, deps); err != nil || policy.Version != 1 {
		t.Fatalf("loadPolicy() = %+v, %v", policy, err)
	}
	if _, err := LoadPolicy(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("LoadPolicy accepted a missing file")
	}
}

func writeFile(t *testing.T, name string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOwnerAndAccountLookups(t *testing.T) {
	info, err := os.Stat(writeFile(t, "file", 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fileOwnerUID(info); !ok {
		t.Fatal("fileOwnerUID rejected a real file stat")
	}
	if _, ok := fileOwnerUID(fakeFileInfo{}); ok {
		t.Fatal("fileOwnerUID accepted an unknown stat type")
	}
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lookupUserID(current.Username); err != nil {
		t.Fatalf("lookupUserID(current) = %v", err)
	}
	if _, err := lookupUserID("harry-no-such-user-b7f3"); err == nil {
		t.Fatal("lookupUserID accepted an unknown user")
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lookupGroupID(group.Name); err != nil {
		t.Fatalf("lookupGroupID(current) = %v", err)
	}
	if _, err := lookupGroupID("harry-no-such-group-b7f3"); err == nil {
		t.Fatal("lookupGroupID accepted an unknown group")
	}
	if _, err := parseAccountID("not-a-number"); err == nil {
		t.Fatal("parseAccountID accepted invalid input")
	}
	if err := validateAccountName("test", "bad\x00name"); err == nil {
		t.Fatal("validateAccountName accepted a control character")
	}
}
