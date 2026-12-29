package jail

import (
	"fmt"
	"strings"
)

var topAllowedFlags = func() map[byte]bool {
	out := make(map[byte]bool)
	for _, token := range strings.Fields("a c d e f g G h H i j J l L m M n N o O p q r s S t T u U v w W x X z Z") {
		out[token[0]] = true
	}
	return out
}()

var topValueFlags = map[byte]bool{
	'g': true, 'G': true, 'j': true, 'J': true, 'L': true, 'M': true,
	'n': true, 'o': true, 'O': true, 'p': true, 't': true, 'T': true, 'U': true,
}

// ValidateTopArgs validates the closed ps option whitelist for jail top.
func ValidateTopArgs(args []string) ([]string, error) {
	if len(args) == 0 {
		return []string{"-ax"}, nil
	}
	out := make([]string, 0, len(args))
	needValue := false
	for _, arg := range args {
		if arg == "" || len(arg) > 64 || hasControl(arg) {
			return nil, fmt.Errorf("invalid top ps argument %q", arg)
		}
		if needValue {
			if !validTopValue(arg) {
				return nil, fmt.Errorf("invalid ps option value %q", arg)
			}
			out = append(out, arg)
			needValue = false
			continue
		}
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") || len(arg) == 1 {
			return nil, fmt.Errorf("unsupported ps option %q", arg)
		}
		chars := arg[1:]
		for index := 0; index < len(chars); index++ {
			flag := chars[index]
			if !topAllowedFlags[flag] {
				return nil, fmt.Errorf("unsupported ps option %q", arg)
			}
			if !topValueFlags[flag] {
				continue
			}
			if index == len(chars)-1 {
				needValue = true
				break
			}
			rest := chars[index+1:]
			if !validTopValue(rest) {
				return nil, fmt.Errorf("invalid ps option value %q", rest)
			}
			break
		}
		out = append(out, arg)
	}
	if needValue {
		return nil, fmt.Errorf("ps option %q requires a value", out[len(out)-1])
	}
	return out, nil
}

func validTopValue(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' || strings.ContainsRune("_.,=+:/%", char)) {
			return false
		}
	}
	return true
}
