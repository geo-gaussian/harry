package limits

import (
	"errors"
	"strings"
	"testing"

	"github.com/geo-gaussian/harry/internal/jail"
)

func TestValidateCanonicalLimits(t *testing.T) {
	cases := []struct {
		name string
		spec jail.ResourceConfig
		want CanonicalLimits
	}{
		{name: "empty", spec: jail.ResourceConfig{}, want: CanonicalLimits{}},
		{
			name: "all fields",
			spec: jail.ResourceConfig{
				CPUs:       "01.50",
				CPUSetCPUs: "2,0-1,3",
				Memory:     "262144k",
				MemorySwap: "1GiB",
				PidsLimit:  64,
			},
			want: CanonicalLimits{CPUs: "1.5", CPUSetCPUs: "0-3", Memory: "256m", MemorySwap: "1g", PidsLimit: 64},
		},
		{
			name: "CPU fraction and set normalization",
			spec: jail.ResourceConfig{CPUs: "000.5", CPUSetCPUs: "0,2"},
			want: CanonicalLimits{CPUs: "0.5", CPUSetCPUs: "0,2"},
		},
		{
			name: "CPU integer and contained range",
			spec: jail.ResourceConfig{CPUs: "2.00", CPUSetCPUs: "0-3,2"},
			want: CanonicalLimits{CPUs: "2", CPUSetCPUs: "0-3"},
		},
		{
			name: "single CPU set and all",
			spec: jail.ResourceConfig{CPUs: "4", CPUSetCPUs: "all"},
			want: CanonicalLimits{CPUs: "4", CPUSetCPUs: "all"},
		},
		{
			name: "bytes and exact quantities",
			spec: jail.ResourceConfig{Memory: "1536b", MemorySwap: "2t"},
			want: CanonicalLimits{Memory: "1536b", MemorySwap: "2t"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := Validate(testCase.spec)
			if err != nil {
				t.Fatalf("Validate error: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("Validate = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

func TestValidateRejectsInvalidLimits(t *testing.T) {
	cases := []struct {
		name  string
		spec  jail.ResourceConfig
		field string
	}{
		{name: "empty CPU dot", spec: jail.ResourceConfig{CPUs: ".5"}, field: cpusField},
		{name: "CPU trailing dot", spec: jail.ResourceConfig{CPUs: "1."}, field: cpusField},
		{name: "CPU three decimals", spec: jail.ResourceConfig{CPUs: "1.234"}, field: cpusField},
		{name: "CPU letters", spec: jail.ResourceConfig{CPUs: "one"}, field: cpusField},
		{name: "CPU multiple dots", spec: jail.ResourceConfig{CPUs: "1.2.3"}, field: cpusField},
		{name: "CPU zero", spec: jail.ResourceConfig{CPUs: "0.00"}, field: cpusField},
		{name: "CPU overflow digits", spec: jail.ResourceConfig{CPUs: "1000000000"}, field: cpusField},
		{name: "CPU overflow percent", spec: jail.ResourceConfig{CPUs: "999999999.99"}, field: cpusField},
		{name: "CPU set space", spec: jail.ResourceConfig{CPUSetCPUs: "0, 1"}, field: cpusetField},
		{name: "CPU set empty", spec: jail.ResourceConfig{CPUSetCPUs: ""}, field: ""},
		{name: "CPU set trailing comma", spec: jail.ResourceConfig{CPUSetCPUs: "1,"}, field: cpusetField},
		{name: "CPU set multiple ranges", spec: jail.ResourceConfig{CPUSetCPUs: "0-1-2"}, field: cpusetField},
		{name: "CPU set reversed", spec: jail.ResourceConfig{CPUSetCPUs: "2-1"}, field: cpusetField},
		{name: "CPU set empty index", spec: jail.ResourceConfig{CPUSetCPUs: "-"}, field: cpusetField},
		{name: "CPU set letter index", spec: jail.ResourceConfig{CPUSetCPUs: "a"}, field: cpusetField},
		{name: "CPU set high index", spec: jail.ResourceConfig{CPUSetCPUs: "0-a"}, field: cpusetField},
		{name: "CPU set index out of range", spec: jail.ResourceConfig{CPUSetCPUs: "1048577"}, field: cpusetField},
		{
			name:  "CPU set index overflow",
			spec:  jail.ResourceConfig{CPUSetCPUs: "999999999999999999999999"},
			field: cpusetField,
		},
		{name: "CPU exceeds set", spec: jail.ResourceConfig{CPUs: "4", CPUSetCPUs: "0-1"}, field: cpusField},
		{name: "memory no digits", spec: jail.ResourceConfig{Memory: "g"}, field: memoryField},
		{name: "memory zero", spec: jail.ResourceConfig{Memory: "0m"}, field: memoryField},
		{name: "memory overflow digits", spec: jail.ResourceConfig{Memory: "18446744073709551616"}, field: memoryField},
		{name: "memory unknown unit", spec: jail.ResourceConfig{Memory: "1x"}, field: memoryField},
		{name: "memory overflow unit", spec: jail.ResourceConfig{Memory: "8192p"}, field: memoryField},
		{name: "swap without memory", spec: jail.ResourceConfig{MemorySwap: "1g"}, field: swapField},
		{name: "swap invalid unit", spec: jail.ResourceConfig{Memory: "1g", MemorySwap: "1x"}, field: swapField},
		{name: "swap below memory", spec: jail.ResourceConfig{Memory: "2g", MemorySwap: "1g"}, field: swapField},
		{name: "negative pids", spec: jail.ResourceConfig{PidsLimit: -1}, field: pidsField},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := Validate(testCase.spec)
			if testCase.field == "" {
				if err != nil {
					t.Fatalf("Validate empty spec error: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidLimit) {
				t.Fatalf("Validate error = %v, want ErrInvalidLimit", err)
			}
			if !strings.Contains(err.Error(), testCase.field) {
				t.Fatalf("error %q does not name field %q", err, testCase.field)
			}
		})
	}
}

func TestQuantityAliases(t *testing.T) {
	aliases := map[string]string{
		"": "1b", "b": "1b",
		"k": "1k", "kb": "1k", "kib": "1k", "ki": "1k",
		"m": "1m", "mb": "1m", "mib": "1m", "mi": "1m",
		"g": "1g", "gb": "1g", "gib": "1g", "gi": "1g",
		"t": "1t", "tb": "1t", "tib": "1t", "ti": "1t",
		"p": "1p", "pb": "1p", "pib": "1p", "pi": "1p",
	}
	for unit, want := range aliases {
		t.Run(unit, func(t *testing.T) {
			bytes, canonical, err := parseQuantity(memoryField, "1"+unit)
			if err != nil {
				t.Fatalf("parseQuantity error: %v", err)
			}
			if bytes != quantityFactors[unit] || canonical != want {
				t.Fatalf("parseQuantity = (%d, %q), want (%d, %q)",
					bytes, canonical, quantityFactors[unit], want)
			}
		})
	}
	for input, want := range map[string]string{"512": "512b", "1024": "1k", "1536b": "1536b", "1KiB": "1k"} {
		t.Run("case "+input, func(t *testing.T) {
			_, canonical, err := parseQuantity(memoryField, input)
			if err != nil || canonical != want {
				t.Fatalf("parseQuantity(%q) = (%q, %v), want %q", input, canonical, err, want)
			}
		})
	}
}

func TestLimitValueConversions(t *testing.T) {
	canonical := CanonicalLimits{CPUs: "1", Memory: "256m"}
	if got := canonical.ResourceConfig(); got.CPUs != "1" || got.Memory != "256m" {
		t.Fatalf("CanonicalLimits.ResourceConfig = %+v", got)
	}
	applied := AppliedLimits{CPUs: "2", PidsLimit: 16}
	if got := applied.ResourceConfig(); got.CPUs != "2" || got.PidsLimit != 16 {
		t.Fatalf("AppliedLimits.ResourceConfig = %+v", got)
	}
}
