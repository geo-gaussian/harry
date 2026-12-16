package build

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/geo-gaussian/harry-potter/internal/jail"
	"github.com/geo-gaussian/harry-potter/internal/jailfile"
)

func resolveOwnership(chown string, passwd, group []byte) (*Ownership, error) {
	if chown == "" {
		return nil, nil
	}
	resolved, err := jail.ResolveUserSpec(chown, passwd, group)
	if err != nil {
		return nil, fmt.Errorf("resolving --chown=%s: %w", chown, err)
	}
	return &Ownership{UID: resolved.UID, GID: resolved.GID}, nil
}

// ApplyChmod applies a validated Docker octal or symbolic chmod expression to
// baseMode. Symlinks are handled by callers and their targets are never modified.
func ApplyChmod(baseMode uint32, isDir bool, expression string) (uint32, error) {
	if expression == "" {
		return baseMode, nil
	}
	if isOctalMode(expression) {
		if len(expression) < 3 || len(expression) > 4 {
			return 0, fmt.Errorf("octal chmod mode %q must have 3 or 4 digits", expression)
		}
		value, _ := strconv.ParseUint(expression, 8, 32)
		return uint32(value) & 0o7777, nil
	}
	mode := baseMode & 0o7777
	for _, clause := range strings.Split(expression, ",") {
		updated, err := applySymbolicClause(mode, isDir, clause)
		if err != nil {
			return 0, err
		}
		mode = updated
	}
	return mode, nil
}

func isOctalMode(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] < '0' || value[index] > '7' {
			return false
		}
	}
	return true
}

func applySymbolicClause(mode uint32, isDir bool, clause string) (uint32, error) {
	if clause == "" {
		return 0, fmt.Errorf("empty symbolic chmod clause")
	}
	index := 0
	var who uint32
	for index < len(clause) && isWhoCharacter(clause[index]) {
		switch clause[index] {
		case 'u':
			who |= 4
		case 'g':
			who |= 2
		case 'o':
			who |= 1
		case 'a':
			who |= 7
		}
		index++
	}
	if index == len(clause) {
		return 0, fmt.Errorf("chmod clause %q has no operation", clause)
	}
	if who == 0 {
		who = 7
	}
	changed := mode
	for index < len(clause) {
		op := clause[index]
		if op != '+' && op != '-' && op != '=' {
			return 0, fmt.Errorf("unexpected character %q in chmod clause %q", op, clause)
		}
		index++
		bits := uint32(0)
		permissions := 0
		for index < len(clause) && !isOperationCharacter(clause[index]) {
			part, err := permissionBits(changed, isDir, who, clause[index])
			if err != nil {
				return 0, err
			}
			bits |= part
			index++
			permissions++
		}
		if permissions == 0 && op != '=' {
			return 0, fmt.Errorf("operation %q in chmod clause %q has no permissions", op, clause)
		}
		switch op {
		case '+':
			changed |= bits
		case '-':
			changed &^= bits
		case '=':
			changed &^= selectedMask(who)
			changed |= bits
		}
	}
	return changed & 0o7777, nil
}

func isWhoCharacter(ch byte) bool {
	return ch == 'u' || ch == 'g' || ch == 'o' || ch == 'a'
}

func isOperationCharacter(ch byte) bool {
	return ch == '+' || ch == '-' || ch == '='
}

func selectedMask(who uint32) uint32 {
	var mask uint32
	if who&4 != 0 {
		mask |= 0o4700
	}
	if who&2 != 0 {
		mask |= 0o2070
	}
	if who&1 != 0 {
		mask |= 0o1007
	}
	return mask
}

func permissionBits(mode uint32, isDir bool, who uint32, permission byte) (uint32, error) {
	var bits uint32
	add := func(user, group, other uint32) {
		if who&4 != 0 {
			bits |= user
		}
		if who&2 != 0 {
			bits |= group
		}
		if who&1 != 0 {
			bits |= other
		}
	}
	switch permission {
	case 'r':
		add(0o400, 0o040, 0o004)
	case 'w':
		add(0o200, 0o020, 0o002)
	case 'x':
		add(0o100, 0o010, 0o001)
	case 'X':
		if isDir || mode&0o111 != 0 {
			add(0o100, 0o010, 0o001)
		}
	case 's':
		if who&4 != 0 {
			bits |= 0o4000
		}
		if who&2 != 0 {
			bits |= 0o2000
		}
	case 't':
		if who&1 != 0 {
			bits |= 0o1000
		}
	case 'u', 'g', 'o':
		source := referenceBits(mode, permission)
		if who&4 != 0 {
			bits |= source << 6
		}
		if who&2 != 0 {
			bits |= source << 3
		}
		if who&1 != 0 {
			bits |= source
		}
	default:
		return 0, fmt.Errorf("unknown permission %q", permission)
	}
	return bits, nil
}

func referenceBits(mode uint32, reference byte) uint32 {
	switch reference {
	case 'u':
		return (mode >> 6) & 7
	case 'g':
		return (mode >> 3) & 7
	default:
		return mode & 7
	}
}

func osFileMode(mode uint32) os.FileMode {
	result := os.FileMode(mode & 0o777)
	if mode&0o4000 != 0 {
		result |= os.ModeSetuid
	}
	if mode&0o2000 != 0 {
		result |= os.ModeSetgid
	}
	if mode&0o1000 != 0 {
		result |= os.ModeSticky
	}
	return result
}

func applyFileMetadata(ops *fileOps, target string, isSymlink, isDir bool, mode uint32,
	owner Ownership, chmod string, profile jailfile.Profile, warnings *[]string) error {
	effective := mode & 0o7777
	if profile.StripImplicitSpecialBits && effective&0o6000 != 0 {
		effective &^= 0o6000
		appendWarning(warnings, "BSD mode stripped implicit setuid/setgid bits from %s", target)
	}
	if chmod != "" && !isSymlink {
		updated, err := ApplyChmod(effective, isDir, chmod)
		if err != nil {
			return fmt.Errorf("applying --chmod to %s: %w", target, err)
		}
		effective = updated
		if profile.WarnExplicitSpecialBits && effective&0o6000 != 0 {
			appendWarning(warnings, "BSD mode honoured explicit special bits on %s", target)
		}
	}
	if isSymlink {
		if err := ops.lchown(target, owner.UID, owner.GID); err != nil {
			return fmt.Errorf("setting ownership on %s: %w", target, err)
		}
		return nil
	}
	if err := ops.chown(target, owner.UID, owner.GID); err != nil {
		return fmt.Errorf("setting ownership on %s: %w", target, err)
	}
	if err := ops.chmod(target, osFileMode(effective)); err != nil {
		return fmt.Errorf("setting mode on %s: %w", target, err)
	}
	return nil
}

func appendWarning(warnings *[]string, format string, args ...any) {
	if warnings == nil {
		return
	}
	*warnings = append(*warnings, fmt.Sprintf(format, args...))
}
