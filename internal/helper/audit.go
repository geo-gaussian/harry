package helper

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/geo-gaussian/harry/internal/helper/protocol"
)

const AuditOutcomeSuccess, AuditOutcomeFailure, AuditOutcomeDenied = "success", "failure", "denied"
const MaxAuditLineBytes, MaxAuditDetailBytes = 4096, 1024

var (
	ErrAuditTooLarge = errors.New("audit record exceeds size limit")
	auditURLSecret   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
	auditPairSecret  = regexp.MustCompile(
		`(?i)\b(password|token|secret|api[_-]?key|authorization|` +
			`env|environment|key)\s*[=:]\s*[^\s,;]+`,
	)
	auditControl = regexp.MustCompile(`[\x00-\x1f\x7f]+`)
)

type AuditRecord struct {
	SchemaVersion int       `json:"schema_version"`
	Timestamp     time.Time `json:"timestamp"`
	RequestID     string    `json:"request_id"`
	PeerUID       uint32    `json:"peer_uid"`
	PeerGID       uint32    `json:"peer_gid"`
	Operation     string    `json:"operation"`
	Outcome       string    `json:"outcome"`
	ErrorCode     string    `json:"error_code,omitempty"`
	ResourceID    string    `json:"resource_id,omitempty"`
	Detail        string    `json:"detail,omitempty"`
}

func validAuditOutcome(outcome string) bool {
	return outcome == AuditOutcomeSuccess || outcome == AuditOutcomeFailure ||
		outcome == AuditOutcomeDenied
}
func (record AuditRecord) Validate() error {
	if record.SchemaVersion != HelperStateVersion {
		return fmt.Errorf("%w: unsupported audit schema version %d", ErrStateInvalid, record.SchemaVersion)
	}
	if !validTimestamp(record.Timestamp) || !validText(record.RequestID, protocol.MaxIDBytes) ||
		!validToken(record.Operation, 128) || !validAuditOutcome(record.Outcome) {
		return fmt.Errorf("%w: invalid audit identity or outcome", ErrStateInvalid)
	}
	if (record.ErrorCode != "" && !protocol.ErrorCode(record.ErrorCode).Valid()) ||
		(record.ResourceID != "" && !validToken(record.ResourceID, 256)) ||
		(record.Detail != "" && !validText(record.Detail, MaxAuditDetailBytes)) {
		return fmt.Errorf("%w: invalid audit optional field", ErrStateInvalid)
	}
	return nil
}
func RedactAuditDetail(detail string) string {
	detail = auditURLSecret.ReplaceAllString(detail, "${1}***@")
	detail = auditPairSecret.ReplaceAllString(detail, "${1}=***")
	detail = auditControl.ReplaceAllString(detail, " ")
	if len(detail) > MaxAuditDetailBytes {
		detail = strings.ToValidUTF8(detail[:MaxAuditDetailBytes], "")
	}
	return detail
}
func (s *HelperState) AppendAudit(record AuditRecord) error {
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	record.SchemaVersion = HelperStateVersion
	if record.Timestamp.IsZero() {
		record.Timestamp = time.Now().UTC()
	}
	record.Detail = RedactAuditDetail(record.Detail)
	if err := record.Validate(); err != nil {
		return err
	}
	data, err := stateMarshal(record)
	if err != nil {
		return fmt.Errorf("encoding audit record: %w", err)
	}
	line := append(data, '\n')
	if len(line) > MaxAuditLineBytes {
		return ErrAuditTooLarge
	}
	existing, err := os.ReadFile(s.auditLog)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("reading audit log: %w", err)
	}
	if len(existing) > 0 && int64(len(existing)+len(line)) > s.maxAuditBytes {
		backup := s.auditLog + ".1"
		if err := stateRemove(backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing audit backup: %w", err)
		}
		if err := stateRename(s.auditLog, backup); err != nil {
			return fmt.Errorf("rotating audit log: %w", err)
		}
		existing = nil
	}
	return writeStateFile(s.auditLog, append(existing, line...))
}
