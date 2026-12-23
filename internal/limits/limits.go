// Package limits validates Phase 3 resource limits and applies them through
// rctl(8) and cpuset(1). Validation is pure; host access goes through
// runner.CommandRunner with separate arguments.
package limits

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
)

// Error classes reported by limit validation and the controller adapter.
var (
	ErrInvalidLimit       = errors.New("invalid resource limit")
	ErrInvalidJail        = errors.New("invalid jail target")
	ErrUnsupportedControl = errors.New("resource limit control is unsupported")
	ErrControlFailed      = errors.New("resource limit control failed")
)

const (
	maxCPUs     = 999_999_999
	maxCPUIndex = 1 << 20
	maxInt64    = int64(1<<63 - 1)
	cpusField   = "cpus"
	cpusetField = "cpuset_cpus"
	memoryField = "memory"
	swapField   = "memory_swap"
	pidsField   = "pids_limit"
	rctlCPU     = "pcpu"
	rctlMemory  = "memoryuse"
	rctlSwap    = "swapuse"
	rctlPids    = "maxproc"
	rctlDeny    = "deny"
	cpusetAll   = "all"
)

var quantityFactors = map[string]int64{
	"": 1, "b": 1,
	"k": 1 << 10, "kb": 1 << 10, "kib": 1 << 10, "ki": 1 << 10,
	"m": 1 << 20, "mb": 1 << 20, "mib": 1 << 20, "mi": 1 << 20,
	"g": 1 << 30, "gb": 1 << 30, "gib": 1 << 30, "gi": 1 << 30,
	"t": 1 << 40, "tb": 1 << 40, "tib": 1 << 40, "ti": 1 << 40,
	"p": 1 << 50, "pb": 1 << 50, "pib": 1 << 50, "pi": 1 << 50,
}

// CanonicalLimits holds normalised requested limit values.
type CanonicalLimits jail.ResourceConfig

// ResourceConfig converts canonical values to the persisted state shape.
func (c CanonicalLimits) ResourceConfig() jail.ResourceConfig { return jail.ResourceConfig(c) }

// AppliedLimits holds values confirmed on the host.
type AppliedLimits jail.ResourceConfig

// ResourceConfig converts applied values to the persisted state shape.
func (a AppliedLimits) ResourceConfig() jail.ResourceConfig { return jail.ResourceConfig(a) }

// Validate normalises limits and rejects malformed, out-of-range, unsupported
// and conflicting values before any host mutation.
func Validate(spec jail.ResourceConfig) (CanonicalLimits, error) {
	var out CanonicalLimits
	var cpuPercent, cpusetCount, memoryBytes, swapBytes int64
	var err error
	if spec.CPUs != "" {
		if out.CPUs, cpuPercent, err = parseCPU(spec.CPUs); err != nil {
			return CanonicalLimits{}, err
		}
	}
	if spec.CPUSetCPUs != "" {
		if out.CPUSetCPUs, cpusetCount, err = parseCPUSet(spec.CPUSetCPUs); err != nil {
			return CanonicalLimits{}, err
		}
	}
	if spec.CPUs != "" && spec.CPUSetCPUs != "" && out.CPUSetCPUs != cpusetAll && cpuPercent > cpusetCount*100 {
		return CanonicalLimits{}, bad(cpusField, "%s exceeds the CPUs in %s %s", out.CPUs, cpusetField, out.CPUSetCPUs)
	}
	if spec.Memory != "" {
		if memoryBytes, out.Memory, err = parseQuantity(memoryField, spec.Memory); err != nil {
			return CanonicalLimits{}, err
		}
	}
	if spec.MemorySwap != "" {
		if spec.Memory == "" {
			return CanonicalLimits{}, bad(swapField, "requires memory")
		}
		if swapBytes, out.MemorySwap, err = parseQuantity(swapField, spec.MemorySwap); err != nil {
			return CanonicalLimits{}, err
		}
		if swapBytes < memoryBytes {
			return CanonicalLimits{}, bad(swapField, "must be at least memory")
		}
	}
	if spec.PidsLimit < 0 {
		return CanonicalLimits{}, bad(pidsField, "must be a positive integer")
	}
	out.PidsLimit = spec.PidsLimit
	return out, nil
}

func bad(field, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrInvalidLimit, field, fmt.Sprintf(format, args...))
}

func allDigits(value string) bool {
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func parseCPU(value string) (string, int64, error) {
	whole, fraction, dotted := strings.Cut(value, ".")
	if whole == "" || !allDigits(whole) || !allDigits(fraction) ||
		(dotted && (fraction == "" || len(fraction) > 2)) {
		return "", 0, bad(cpusField, "must be a positive decimal CPU count with at most two decimal places")
	}
	trimmed := strings.TrimLeft(whole, "0")
	if len(trimmed) > 9 {
		return "", 0, bad(cpusField, "is out of range")
	}
	if trimmed == "" {
		trimmed = "0"
	}
	wholeValue, _ := strconv.ParseInt(trimmed, 10, 64)
	fractionValue := int64(0)
	for _, char := range fraction {
		fractionValue = fractionValue*10 + int64(char-'0')
	}
	if len(fraction) == 1 {
		fractionValue *= 10
	}
	percent := wholeValue*100 + fractionValue
	if percent <= 0 {
		return "", 0, bad(cpusField, "must be positive")
	}
	if percent > maxCPUs*100 {
		return "", 0, bad(cpusField, "is out of range")
	}
	canonical := strconv.FormatInt(wholeValue, 10)
	if trimmedFraction := strings.TrimRight(fraction, "0"); trimmedFraction != "" {
		canonical += "." + trimmedFraction
	}
	return canonical, percent, nil
}

func parseCPUSet(value string) (string, int64, error) {
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return "", 0, bad(cpusetField, "must be a CPU list or range")
	}
	if value == cpusetAll {
		return cpusetAll, 0, nil
	}
	parts := strings.Split(value, ",")
	ranges := make([][2]int64, 0, len(parts))
	for _, part := range parts {
		if part == "" || strings.Count(part, "-") > 1 {
			return "", 0, bad(cpusetField, "invalid entry %q", part)
		}
		low, high, found := strings.Cut(part, "-")
		if !found {
			high = low
		}
		start, err := parseCPUIndex(low)
		if err != nil {
			return "", 0, err
		}
		end, err := parseCPUIndex(high)
		if err != nil {
			return "", 0, err
		}
		if start > end {
			return "", 0, bad(cpusetField, "range %q is reversed", part)
		}
		ranges = append(ranges, [2]int64{start, end})
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	merged := ranges[:0]
	for _, current := range ranges {
		if len(merged) > 0 && current[0] <= merged[len(merged)-1][1]+1 {
			if current[1] > merged[len(merged)-1][1] {
				merged[len(merged)-1][1] = current[1]
			}
			continue
		}
		merged = append(merged, current)
	}
	labels := make([]string, 0, len(merged))
	count := int64(0)
	for _, span := range merged {
		count += span[1] - span[0] + 1
		if span[0] == span[1] {
			labels = append(labels, strconv.FormatInt(span[0], 10))
			continue
		}
		labels = append(labels, strconv.FormatInt(span[0], 10)+"-"+strconv.FormatInt(span[1], 10))
	}
	return strings.Join(labels, ","), count, nil
}

func parseCPUIndex(value string) (int64, error) {
	if value == "" || !allDigits(value) {
		return 0, bad(cpusetField, "invalid CPU index %q", value)
	}
	index, err := strconv.ParseUint(value, 10, 64)
	if err != nil || index > maxCPUIndex {
		return 0, bad(cpusetField, "CPU index %q is out of range", value)
	}
	return int64(index), nil
}

func parseQuantity(field, value string) (int64, string, error) {
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, "", bad(field, "must be a positive quantity")
	}
	amount, err := strconv.ParseUint(value[:end], 10, 64)
	if err != nil {
		return 0, "", bad(field, "is out of range")
	}
	if amount == 0 {
		return 0, "", bad(field, "must be positive")
	}
	unit := strings.ToLower(value[end:])
	factor, ok := quantityFactors[unit]
	if !ok {
		return 0, "", bad(field, "unsupported unit %q", value[end:])
	}
	if amount > uint64(maxInt64/factor) {
		return 0, "", bad(field, "is out of range")
	}
	bytes := int64(amount) * factor
	for _, candidate := range []struct {
		suffix string
		factor int64
	}{
		{"p", 1 << 50}, {"t", 1 << 40}, {"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10},
	} {
		if bytes%candidate.factor == 0 {
			return bytes, strconv.FormatInt(bytes/candidate.factor, 10) + candidate.suffix, nil
		}
	}
	return bytes, strconv.FormatInt(bytes, 10) + "b", nil
}
