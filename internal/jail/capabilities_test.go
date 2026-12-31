package jail

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestCanonicalCapabilities(t *testing.T) {
	capabilities := CanonicalCapabilities()
	want := []Capability{CapabilitySysVMsg, CapabilitySysVSem, CapabilitySysVShm}
	if !reflect.DeepEqual(capabilities, want) {
		t.Fatalf("CanonicalCapabilities = %v, want %v", capabilities, want)
	}
	capabilities[0] = "changed"
	if CanonicalCapabilities()[0] != CapabilitySysVMsg {
		t.Fatal("CanonicalCapabilities returned an alias of its storage")
	}
}

func TestParseCapabilities(t *testing.T) {
	if got, err := ParseCapabilities(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty ParseCapabilities = %v, %v", got, err)
	}
	got, err := ParseCapabilities([]string{" sysvshm ", "sysvsem", "sysvshm\t"})
	if err != nil || !reflect.DeepEqual(got, []Capability{CapabilitySysVSem, CapabilitySysVShm}) {
		t.Fatalf("partial ParseCapabilities = %v, %v", got, err)
	}
	got, err = ParseCapabilities([]string{"sysvipc", "sysvmsg"})
	if err != nil || !reflect.DeepEqual(got,
		[]Capability{CapabilitySysVMsg, CapabilitySysVSem, CapabilitySysVShm}) {
		t.Fatalf("alias ParseCapabilities = %v, %v", got, err)
	}
	for _, token := range []string{
		"", " \t", "SYSVSHM", "inherit", "disable", "ALL", "allow.sysvipc",
		"sysvshm=inherit", "sysvshm\x00", "sysvipc extra",
	} {
		if _, err := ParseCapabilities([]string{token}); !errors.Is(err, ErrInvalidCapability) {
			t.Errorf("ParseCapabilities(%q) error = %v, want ErrInvalidCapability", token, err)
		}
	}
}

func TestValidateCapabilities(t *testing.T) {
	if err := ValidateCapabilities(nil); err != nil {
		t.Fatalf("nil capabilities = %v", err)
	}
	if err := ValidateCapabilities([]Capability{}); err != nil {
		t.Fatalf("empty capabilities = %v", err)
	}
	if err := ValidateCapabilities([]Capability{CapabilitySysVMsg, CapabilitySysVSem, CapabilitySysVShm}); err != nil {
		t.Fatalf("sorted capabilities = %v", err)
	}
	for _, capabilities := range [][]Capability{
		{"sysvipc"},
		{CapabilitySysVShm, CapabilitySysVSem},
		{CapabilitySysVShm, CapabilitySysVShm},
		{"inherit"},
		{"allow.sysvipc"},
		{"sysvshm\x00"},
	} {
		if err := ValidateCapabilities(capabilities); !errors.Is(err, ErrInvalidCapability) {
			t.Errorf("ValidateCapabilities(%v) error = %v, want ErrInvalidCapability", capabilities, err)
		}
	}
}

func TestResolveCapabilities(t *testing.T) {
	got, err := ResolveCapabilities([]string{"sysvipc", "sysvshm"}, []string{"sysvsem"})
	if err != nil || !reflect.DeepEqual(got, []Capability{CapabilitySysVMsg, CapabilitySysVShm}) {
		t.Fatalf("ResolveCapabilities = %v, %v", got, err)
	}
	got, err = ResolveCapabilities([]string{"sysvshm"}, []string{"sysvsem"})
	if err != nil || !reflect.DeepEqual(got, []Capability{CapabilitySysVShm}) {
		t.Fatalf("drop absent = %v, %v", got, err)
	}
	got, err = ResolveCapabilities([]string{"sysvshm"}, []string{"sysvipc"})
	if err != nil || len(got) != 0 {
		t.Fatalf("drop alias = %v, %v", got, err)
	}
	if _, err := ResolveCapabilities([]string{"bad"}, nil); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("invalid add = %v", err)
	}
	if _, err := ResolveCapabilities(nil, []string{"bad"}); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("invalid drop = %v", err)
	}
}

func TestCapabilityJSONUsesCanonicalField(t *testing.T) {
	record := Jail{Capabilities: []Capability{CapabilitySysVMsg, CapabilitySysVShm}}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"capabilities":["sysvmsg","sysvshm"]`) {
		t.Fatalf("JSON = %s", data)
	}
	var decoded Jail
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded.Capabilities, record.Capabilities) {
		t.Fatalf("decoded capabilities = %v", decoded.Capabilities)
	}
	empty, err := json.Marshal(Jail{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "capabilities") {
		t.Fatalf("empty capabilities were serialized: %s", empty)
	}
}
