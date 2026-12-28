package jailimage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/geo-gaussian/harry/internal/build"
	"github.com/geo-gaussian/harry/internal/image"
	"github.com/geo-gaussian/harry/internal/jail"
	"github.com/geo-gaussian/harry/internal/jailfile"
)

var allowedCommitChanges = map[string]bool{
	"ENV": true, "EXPOSE": true, "WORKDIR": true, "USER": true, "SHELL": true,
	"LABEL": true, "MAINTAINER": true, "ENTRYPOINT": true, "CMD": true,
	"VOLUME": true, "STOPSIGNAL": true, "HEALTHCHECK": true,
}

var (
	secretURLPattern  = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
	secretPairPattern = regexp.MustCompile(`(?i)\b(password|secret|token|key|api[_-]?key)\s*[=:]\s*[^\s,;]+`)
)

func containsControl(value string) bool {
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return true
		}
	}
	return false
}

func (o *Operations) changeDigest(changes []DiffEntry, root string) (string, error) {
	entries := make([]build.ContextEntry, 0, len(changes))
	for _, change := range changes {
		relative := strings.TrimPrefix(change.Path, "/")
		if change.Kind == DiffDeleted {
			entries = append(entries, build.ContextEntry{Path: relative, Type: build.ContextEntryType("deleted")})
			continue
		}
		absolute := filepath.Join(root, filepath.FromSlash(relative))
		info, err := o.lstat(absolute)
		if err != nil {
			return "", fmt.Errorf("%w: reading changed path %s: %v", ErrSourceUnavailable, change.Path, err)
		}
		entry := build.ContextEntry{Path: relative, Mode: unixMode(info.Mode())}
		switch {
		case info.Mode().IsRegular():
			digest, size, err := o.hashFile(absolute)
			if err != nil {
				return "", fmt.Errorf("%w: hashing changed path %s: %v", ErrSourceUnavailable, change.Path, err)
			}
			entry.Type = build.ContextEntryType(change.Kind + ":file")
			entry.Size = size
			entry.Digest = digest
		case info.IsDir():
			entry.Type = build.ContextEntryType(change.Kind + ":dir")
		case info.Mode()&os.ModeSymlink != 0:
			target, err := o.readLink(absolute)
			if err != nil {
				return "", fmt.Errorf("%w: reading symlink %s: %v", ErrSourceUnavailable, change.Path, err)
			}
			if err := validateCommitLink(absolute, target, root); err != nil {
				return "", fmt.Errorf("%w: symlink %s: %v", ErrInvalidOptions, change.Path, err)
			}
			entry.Type = build.ContextEntryType(change.Kind + ":symlink")
			entry.LinkTarget = filepath.ToSlash(target)
		default:
			return "", fmt.Errorf("%w: %s is a special file", ErrInvalidOptions, change.Path)
		}
		entries = append(entries, entry)
	}
	return build.ContentDigest(entries), nil
}

func (o *Operations) hashFile(absolute string) (string, int64, error) {
	file, err := o.open(absolute)
	if err != nil {
		return "", 0, err
	}
	digest := sha256.New()
	size, copyErr := io.Copy(digest, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", 0, copyErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	return "sha256:" + hex.EncodeToString(digest.Sum(nil)), size, nil
}

func unixMode(mode os.FileMode) uint32 {
	value := uint32(mode.Perm())
	if mode&os.ModeSetuid != 0 {
		value |= 0o4000
	}
	if mode&os.ModeSetgid != 0 {
		value |= 0o2000
	}
	if mode&os.ModeSticky != 0 {
		value |= 0o1000
	}
	return value
}

func validateCommitLink(absolute, target, root string) error {
	if target == "" {
		return errors.New("link target is empty")
	}
	if filepath.IsAbs(target) || strings.HasPrefix(target, "/") {
		return fmt.Errorf("link target %q is absolute", target)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(absolute), filepath.FromSlash(target)))
	relative, err := filepath.Rel(root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("link target %q escapes the jail root", target)
	}
	return nil
}

func commitSummary(jailName, author, message string) string {
	parts := []string{"COMMIT"}
	if strings.TrimSpace(message) != "" {
		parts = append(parts, redactText(message))
	}
	if strings.TrimSpace(author) != "" {
		parts = append(parts, "author: "+redactText(author))
	}
	if len(parts) == 1 {
		parts = append(parts, jailName)
	}
	summary := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if len(summary) > 512 {
		summary = strings.TrimSpace(summary[:512])
	}
	return summary
}

func redactText(value string) string {
	value = secretURLPattern.ReplaceAllString(value, `${1}***@`)
	return secretPairPattern.ReplaceAllString(value, `${1}=***`)
}

func parseCommitTag(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(trimmed, "@") {
		return "", "", fmt.Errorf("%w: invalid commit tag %q", ErrInvalidOptions, raw)
	}
	lastSlash := strings.LastIndex(trimmed, "/")
	if strings.LastIndex(trimmed, ":") <= lastSlash {
		trimmed += ":latest"
	}
	parsed, err := image.ParseReference(trimmed)
	if err != nil || parsed.Digest != "" {
		return "", "", fmt.Errorf("%w: invalid commit tag %q", ErrInvalidOptions, raw)
	}
	return parsed.Repository, parsed.Tag, nil
}

func parseChangeConfig(base jail.ImageConfig, changes []string) (jail.ImageConfig, error) {
	config := base.Clone()
	if len(changes) > 0 {
		for _, change := range changes {
			if strings.TrimSpace(change) == "" || containsControl(change) {
				return jail.ImageConfig{}, fmt.Errorf(
					"%w: change instruction is empty or contains control characters",
					ErrInvalidOptions,
				)
			}
		}
		source := "FROM commit:latest\n" + strings.Join(changes, "\n") + "\n"
		instructions, err := jailfile.Parse([]byte(source), jailfile.ModeDocker)
		if err != nil {
			return jail.ImageConfig{}, fmt.Errorf("%w: invalid --change: %s", ErrInvalidOptions, redactText(err.Error()))
		}
		metadata := instructions[1:]
		for _, instruction := range metadata {
			if !allowedCommitChanges[instruction.Kind] {
				return jail.ImageConfig{}, fmt.Errorf("%w: --change %s is not a metadata instruction",
					ErrInvalidOptions, instruction.Kind)
			}
		}
		config, err = jailfile.Compose(base, metadata)
		if err != nil {
			return jail.ImageConfig{}, fmt.Errorf("%w: invalid --change: %s", ErrInvalidOptions, redactText(err.Error()))
		}
	}
	if err := config.Validate(); err != nil {
		return jail.ImageConfig{}, fmt.Errorf("%w: image config: %s", ErrInvalidOptions, redactText(err.Error()))
	}
	return config, nil
}

func resolveChangeUser(config *jail.ImageConfig, passwd, group []byte) error {
	if err := jail.ResolveUserIDs(config, passwd, group); err != nil {
		return fmt.Errorf("%w: resolving image USER %s: %s", ErrInvalidOptions, config.User, redactText(err.Error()))
	}
	if err := config.Validate(); err != nil {
		return fmt.Errorf("%w: image config: %s", ErrInvalidOptions, redactText(err.Error()))
	}
	return nil
}

func (o *Operations) commitConfig(ctx context.Context, base jail.ImageConfig,
	changes []string, root string) (jail.ImageConfig, error) {
	config, err := parseChangeConfig(base, changes)
	if err != nil {
		return jail.ImageConfig{}, err
	}
	if config.User != "" && (config.UserID == nil || config.GroupID == nil) {
		passwd, err := o.readFile(filepath.Join(root, "etc", "passwd"))
		if err != nil {
			return jail.ImageConfig{}, fmt.Errorf("reading jail passwd database: %w", err)
		}
		group, err := o.readFile(filepath.Join(root, "etc", "group"))
		if err != nil {
			return jail.ImageConfig{}, fmt.Errorf("reading jail group database: %w", err)
		}
		if err := resolveChangeUser(&config, passwd, group); err != nil {
			return jail.ImageConfig{}, err
		}
	}
	return config, nil
}

func importSummary(message string) string {
	parts := []string{"IMPORT"}
	if strings.TrimSpace(message) != "" {
		parts = append(parts, redactText(message))
	}
	summary := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if len(summary) > 512 {
		summary = strings.TrimSpace(summary[:512])
	}
	return summary
}
