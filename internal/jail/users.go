package jail

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Error classes for image user and group lookup.
var (
	// ErrInvalidUserSpec reports a malformed user[:group] specification.
	ErrInvalidUserSpec = errors.New("invalid user or group specification")
	// ErrUnknownUser reports a named user missing from the image passwd file.
	ErrUnknownUser = errors.New("unknown image user")
	// ErrUnknownGroup reports a named group missing from the image group file.
	ErrUnknownGroup = errors.New("unknown image group")
)

// ResolvedUser is a numeric identity resolved against image databases.
type ResolvedUser struct {
	UID int
	GID int
}

type passwdEntry struct {
	uid int
	gid int
}

// ValidateUserSpec checks user[:group] names and numeric IDs.
func ValidateUserSpec(spec string) error {
	if spec == "" {
		return fmt.Errorf("%w: user is empty", ErrInvalidUserSpec)
	}
	if strings.Count(spec, ":") > 1 {
		return fmt.Errorf("%w: user %q must be user or user:group", ErrInvalidUserSpec, spec)
	}
	user, group, hasGroup := strings.Cut(spec, ":")
	if err := validateIdentityPart(user); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidUserSpec, err)
	}
	if hasGroup {
		if group == "" {
			return fmt.Errorf("%w: user %q has an empty group", ErrInvalidUserSpec, spec)
		}
		if err := validateIdentityPart(group); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidUserSpec, err)
		}
	}
	return nil
}

// ResolveUserSpec resolves Docker user[:group] rules against image passwd and
// group file contents. A named user without a group uses its primary gid; a
// numeric user without a group uses the same numeric gid.
func ResolveUserSpec(spec string, passwd, group []byte) (ResolvedUser, error) {
	if err := ValidateUserSpec(spec); err != nil {
		return ResolvedUser{}, err
	}
	passwdEntries, err := parsePasswd(passwd)
	if err != nil {
		return ResolvedUser{}, err
	}
	groupEntries, err := parseGroup(group)
	if err != nil {
		return ResolvedUser{}, err
	}
	userPart, groupPart, hasGroup := strings.Cut(spec, ":")
	var uid, gid int
	if isNumeric(userPart) {
		uid, _ = parseID(userPart)
	} else {
		entry, ok := passwdEntries[userPart]
		if !ok {
			return ResolvedUser{}, fmt.Errorf("%w: %q", ErrUnknownUser, userPart)
		}
		uid = entry.uid
		if !hasGroup {
			gid = entry.gid
		}
	}
	if hasGroup {
		if isNumeric(groupPart) {
			gid, _ = parseID(groupPart)
		} else {
			value, ok := groupEntries[groupPart]
			if !ok {
				return ResolvedUser{}, fmt.Errorf("%w: %q", ErrUnknownGroup, groupPart)
			}
			gid = value
		}
	} else if isNumeric(userPart) {
		gid = uid
	}
	return ResolvedUser{UID: uid, GID: gid}, nil
}

// ResolveUserIDs resolves config.User into stored numeric IDs.
func ResolveUserIDs(config *ImageConfig, passwd, group []byte) error {
	if config.User == "" {
		config.UserID = nil
		config.GroupID = nil
		return nil
	}
	resolved, err := ResolveUserSpec(config.User, passwd, group)
	if err != nil {
		return err
	}
	uid := resolved.UID
	gid := resolved.GID
	config.UserID = &uid
	config.GroupID = &gid
	return nil
}

func parsePasswd(data []byte) (map[string]passwdEntry, error) {
	entries := make(map[string]passwdEntry)
	for number, line := range databaseLines(data) {
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			return nil, fmt.Errorf("%w: passwd line %d has fewer than four fields", ErrInvalidUserSpec, number)
		}
		if fields[0] == "" {
			return nil, fmt.Errorf("%w: passwd line %d has an empty name", ErrInvalidUserSpec, number)
		}
		uid, err := parseID(fields[2])
		if err != nil {
			return nil, fmt.Errorf("%w: passwd line %d uid: %v", ErrInvalidUserSpec, number, err)
		}
		gid, err := parseID(fields[3])
		if err != nil {
			return nil, fmt.Errorf("%w: passwd line %d gid: %v", ErrInvalidUserSpec, number, err)
		}
		if _, exists := entries[fields[0]]; !exists {
			entries[fields[0]] = passwdEntry{uid: uid, gid: gid}
		}
	}
	return entries, nil
}

func parseGroup(data []byte) (map[string]int, error) {
	entries := make(map[string]int)
	for number, line := range databaseLines(data) {
		fields := strings.Split(line, ":")
		if len(fields) < 3 {
			return nil, fmt.Errorf("%w: group line %d has fewer than three fields", ErrInvalidUserSpec, number)
		}
		if fields[0] == "" {
			return nil, fmt.Errorf("%w: group line %d has an empty name", ErrInvalidUserSpec, number)
		}
		gid, err := parseID(fields[2])
		if err != nil {
			return nil, fmt.Errorf("%w: group line %d gid: %v", ErrInvalidUserSpec, number, err)
		}
		if _, exists := entries[fields[0]]; !exists {
			entries[fields[0]] = gid
		}
	}
	return entries, nil
}

func databaseLines(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	lines := make([]string, 0)
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func validateIdentityPart(value string) error {
	if value == "" {
		return fmt.Errorf("user or group is empty")
	}
	if strings.ContainsAny(value, " \t\r\n:/\\") || strings.ContainsRune(value, 0) {
		return fmt.Errorf("user or group %q contains invalid characters", value)
	}
	if isNumeric(value) {
		if _, err := parseID(value); err != nil {
			return fmt.Errorf("numeric id %q: %v", value, err)
		}
		return nil
	}
	if !isNameStart(rune(value[0])) {
		return fmt.Errorf("user or group %q must start with a letter or underscore", value)
	}
	for _, char := range value {
		if !isNameByte(char) {
			return fmt.Errorf("user or group %q is not a valid name or numeric id", value)
		}
	}
	return nil
}

func isNumeric(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func parseID(value string) (int, error) {
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil || parsed > math.MaxUint32 {
		return 0, fmt.Errorf("numeric id %q is out of range", value)
	}
	return int(parsed), nil
}

func isNameStart(ch rune) bool {
	return ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
}

func isNameByte(ch rune) bool {
	return isNameStart(ch) || (ch >= '0' && ch <= '9') || ch == '.' || ch == '-'
}
