package lifecycle

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

func TestParsePortBinding(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  jail.PortBinding
	}{
		{
			name:  "host port and jail port",
			value: "8080:80",
			want:  jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
		},
		{
			name:  "host address and udp",
			value: "127.0.0.1:8080:80/udp",
			want:  jail.PortBinding{HostIP: "127.0.0.1", HostPort: "8080", JailPort: "80", Protocol: "udp"},
		},
		{
			name:  "protocol is case insensitive",
			value: "08080:080/TCP",
			want:  jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
		},
		{
			name:  "whitespace is trimmed",
			value: " 8080:80 ",
			want:  jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
		},
		{
			name:  "explicit wildcard host",
			value: "0.0.0.0:8080:80",
			want:  jail.PortBinding{HostIP: "0.0.0.0", HostPort: "8080", JailPort: "80", Protocol: "tcp"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ParsePortBinding(testCase.value)
			if err != nil {
				t.Fatalf("ParsePortBinding(%q) error: %v", testCase.value, err)
			}
			if got != testCase.want {
				t.Errorf("ParsePortBinding(%q) = %+v, want %+v", testCase.value, got, testCase.want)
			}
		})
	}
}

func TestParsePortBindingRejectsInvalidValues(t *testing.T) {
	values := []string{
		"",
		"   ",
		"8080",
		"8080:80:90:100",
		":8080:80",
		"127.0.0.1::80",
		"127.0.0.1:8080:",
		"127.0.0.1:0:80",
		"127.0.0.1:8080:0",
		"127.0.0.1:65536:80",
		"127.0.0.1:8080:65536",
		"127.0.0.1:abc:80",
		"127.0.0.1:8080:abc",
		"127.0.0.1:+8080:80",
		"127.0.0.1:-1:80",
		"example.com:8080:80",
		"::1:8080:80",
		"127.0.0.1:8080:80/icmp",
		"127.0.0.1:8080:80/",
		"127.0.0.1:8080:80/tcp/udp",
		"/tcp",
	}

	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			if _, err := ParsePortBinding(value); !errors.Is(err, ErrInvalidPortBinding) {
				t.Errorf("ParsePortBinding(%q) error = %v, want ErrInvalidPortBinding", value, err)
			}
		})
	}
}

func TestParsePublish(t *testing.T) {
	bindings, err := ParsePublish([]string{
		"8080:80",
		"8081:80/udp",
		"127.0.0.1:8082:80",
	})
	if err != nil {
		t.Fatalf("ParsePublish error: %v", err)
	}
	if len(bindings) != 3 {
		t.Fatalf("bindings = %+v, want three", bindings)
	}
	if bindings[0].HostPort != "8080" || bindings[1].Protocol != "udp" || bindings[2].HostIP != "127.0.0.1" {
		t.Errorf("bindings = %+v", bindings)
	}
}

func TestParsePublishAllowsDifferentProtocolsAndHosts(t *testing.T) {
	bindings, err := ParsePublish([]string{
		"8080:80",
		"8080:80/udp",
		"127.0.0.1:8080:80",
	})
	if err != nil {
		t.Fatalf("ParsePublish error: %v", err)
	}
	if len(bindings) != 3 {
		t.Fatalf("bindings = %+v, want three", bindings)
	}
}

func TestParsePublishRejectsDuplicateHostPorts(t *testing.T) {
	_, err := ParsePublish([]string{"8080:80", "8080:81"})
	if !errors.Is(err, ErrInvalidPortBinding) {
		t.Fatalf("ParsePublish error = %v, want ErrInvalidPortBinding", err)
	}
	if !strings.Contains(err.Error(), "repeats") {
		t.Errorf("error %q does not explain the duplicate", err)
	}
}

func TestParsePublishRejectsAnInvalidMember(t *testing.T) {
	if _, err := ParsePublish([]string{"8080:80", "bad"}); !errors.Is(err, ErrInvalidPortBinding) {
		t.Fatalf("ParsePublish error = %v, want ErrInvalidPortBinding", err)
	}
}

func TestParsePublishAcceptsNoValues(t *testing.T) {
	bindings, err := ParsePublish(nil)
	if err != nil {
		t.Fatalf("ParsePublish error: %v", err)
	}
	if len(bindings) != 0 {
		t.Errorf("bindings = %+v, want none", bindings)
	}
}
