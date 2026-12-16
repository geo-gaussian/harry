package jail

import (
	"errors"
	"testing"
)

const testPasswd = "root:x:0:0:root:/root:/bin/sh\n" +
	"alice:x:1000:1001:Alice:/home/alice:/bin/sh\n" +
	"root:x:9:9:duplicate:/dup:/bin/sh\n"

const testGroup = "# comment\r\n" +
	"wheel:x:0:root\n" +
	"staff:x:1000:\n" +
	"\n" +
	"staff:x:2000:duplicate\n"

func TestValidateUserSpec(t *testing.T) {
	for _, spec := range []string{"root", "1000", "root:wheel", "1000:1000", "app_user:app-group", "a.b-c:d.e"} {
		if err := ValidateUserSpec(spec); err != nil {
			t.Errorf("ValidateUserSpec(%q) error: %v", spec, err)
		}
	}
	for _, spec := range []string{
		"", ":1000", "1000:", "root:1:2", "bad/name", "bad name", "1abc", "99999999999999999999",
		"root:bad/group", "-leading", "user\x00", "user:", "bad@name",
	} {
		if err := ValidateUserSpec(spec); !errors.Is(err, ErrInvalidUserSpec) {
			t.Errorf("ValidateUserSpec(%q) error = %v, want ErrInvalidUserSpec", spec, err)
		}
	}
	if isNumeric("") {
		t.Error("isNumeric accepted an empty string")
	}
}

func TestResolveUserSpec(t *testing.T) {
	passwd := []byte(testPasswd)
	group := []byte(testGroup)
	cases := []struct {
		spec string
		want ResolvedUser
	}{
		{spec: "root", want: ResolvedUser{UID: 0, GID: 0}},
		{spec: "root:wheel", want: ResolvedUser{UID: 0, GID: 0}},
		{spec: "alice", want: ResolvedUser{UID: 1000, GID: 1001}},
		{spec: "alice:staff", want: ResolvedUser{UID: 1000, GID: 1000}},
		{spec: "alice:2000", want: ResolvedUser{UID: 1000, GID: 2000}},
		{spec: "1000", want: ResolvedUser{UID: 1000, GID: 1000}},
		{spec: "1000:staff", want: ResolvedUser{UID: 1000, GID: 1000}},
		{spec: "1000:2000", want: ResolvedUser{UID: 1000, GID: 2000}},
		{spec: "1234", want: ResolvedUser{UID: 1234, GID: 1234}},
	}
	for _, testCase := range cases {
		got, err := ResolveUserSpec(testCase.spec, passwd, group)
		if err != nil || got != testCase.want {
			t.Errorf("ResolveUserSpec(%q) = %+v, %v; want %+v", testCase.spec, got, err, testCase.want)
		}
	}
	if got, err := ResolveUserSpec("1234:5678", nil, nil); err != nil || got != (ResolvedUser{UID: 1234, GID: 5678}) {
		t.Errorf("numeric without databases = %+v, %v", got, err)
	}
	if _, err := ResolveUserSpec("bob", passwd, group); !errors.Is(err, ErrUnknownUser) {
		t.Errorf("unknown user error = %v", err)
	}
	if _, err := ResolveUserSpec("alice:absent", passwd, group); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("unknown group error = %v", err)
	}
	if _, err := ResolveUserSpec("1234:absent", passwd, group); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("numeric unknown group error = %v", err)
	}
	if _, err := ResolveUserSpec("bad/name", passwd, group); !errors.Is(err, ErrInvalidUserSpec) {
		t.Errorf("invalid spec error = %v", err)
	}
	if _, err := ResolveUserSpec("999999999999", nil, nil); !errors.Is(err, ErrInvalidUserSpec) {
		t.Errorf("overflow uid error = %v", err)
	}
	if _, err := ResolveUserSpec("1234:999999999999", nil, nil); !errors.Is(err, ErrInvalidUserSpec) {
		t.Errorf("overflow gid error = %v", err)
	}
}

func TestResolveUserDatabasesRejectMalformedEntries(t *testing.T) {
	badPasswd := []map[string]string{
		{"short": "root:x:0"},
		{"empty name": ":x:0:0"},
		{"bad uid": "root:x:abc:0"},
		{"bad gid": "root:x:0:abc"},
	}
	for _, item := range badPasswd {
		for name, line := range item {
			if _, err := ResolveUserSpec("1234", []byte(line), nil); !errors.Is(err, ErrInvalidUserSpec) {
				t.Errorf("passwd %s error = %v, want ErrInvalidUserSpec", name, err)
			}
		}
	}
	badGroup := []map[string]string{
		{"short": "wheel:x"},
		{"empty name": ":x:0"},
		{"bad gid": "wheel:x:abc"},
	}
	for _, item := range badGroup {
		for name, line := range item {
			if _, err := ResolveUserSpec("1234:wheel", nil, []byte(line)); !errors.Is(err, ErrInvalidUserSpec) {
				t.Errorf("group %s error = %v, want ErrInvalidUserSpec", name, err)
			}
		}
	}
	if _, err := ResolveUserSpec("1234", []byte(""), []byte("")); err != nil {
		t.Errorf("empty databases rejected numeric user: %v", err)
	}
	if _, err := ResolveUserSpec("alice", []byte("alice:x:1000:1000\n"), nil); err != nil {
		t.Errorf("named user without group database: %v", err)
	}
}

func TestResolveUserIDs(t *testing.T) {
	config := ImageConfig{User: "alice"}
	if err := ResolveUserIDs(&config, []byte(testPasswd), []byte(testGroup)); err != nil {
		t.Fatalf("ResolveUserIDs error: %v", err)
	}
	if config.UserID == nil || config.GroupID == nil || *config.UserID != 1000 || *config.GroupID != 1001 {
		t.Errorf("resolved config = %+v", config)
	}
	if err := ResolveUserIDs(&config, nil, nil); err == nil {
		t.Error("ResolveUserIDs accepted an unresolvable user")
	}
	empty := ImageConfig{UserID: config.UserID, GroupID: config.GroupID}
	if err := ResolveUserIDs(&empty, nil, nil); err != nil || empty.UserID != nil || empty.GroupID != nil {
		t.Errorf("empty user ResolveUserIDs = %+v, %v", empty, err)
	}
}
