package helper

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const JournalPending, JournalApplying = "pending", "applying"
const JournalCommitted, JournalRolledBack = "committed", "rolled_back"

type JournalSentinels struct {
	Datasets   []string `json:"datasets,omitempty"`
	Snapshots  []string `json:"snapshots,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Interfaces []string `json:"interfaces,omitempty"`
	Anchors    []string `json:"anchors,omitempty"`
	Leases     []string `json:"leases,omitempty"`
}
type OperationJournal struct {
	ID         string           `json:"id"`
	Operation  string           `json:"operation"`
	OwnerUID   uint32           `json:"owner_uid"`
	ResourceID string           `json:"resource_id"`
	Phase      string           `json:"phase"`
	Sentinels  JournalSentinels `json:"sentinels"`
	StartedAt  time.Time        `json:"started_at"`
	UpdatedAt  time.Time        `json:"updated_at"`
}
type journalDocument struct {
	SchemaVersion int `json:"schema_version"`
	OperationJournal
}

func (sentinels JournalSentinels) Validate() error {
	lists := [][]string{
		sentinels.Datasets, sentinels.Snapshots, sentinels.Paths,
		sentinels.Interfaces, sentinels.Anchors, sentinels.Leases,
	}
	for _, values := range lists {
		for _, value := range values {
			if !validText(value, 512) {
				return fmt.Errorf("%w: invalid journal sentinel", ErrStateInvalid)
			}
		}
	}
	return nil
}
func validJournalPhase(phase string) bool {
	return phase == JournalPending || phase == JournalApplying ||
		phase == JournalCommitted || phase == JournalRolledBack
}
func (journal OperationJournal) Validate() error {
	if !stateIDPattern.MatchString(journal.ID) || !journalOperationPattern.MatchString(journal.Operation) ||
		!validToken(journal.ResourceID, 256) || !validJournalPhase(journal.Phase) {
		return fmt.Errorf("%w: invalid journal identity or phase", ErrStateInvalid)
	}
	if !validTimestamp(journal.StartedAt) || !validTimestamp(journal.UpdatedAt) ||
		journal.UpdatedAt.Before(journal.StartedAt) {
		return fmt.Errorf("%w: invalid journal timestamps", ErrStateInvalid)
	}
	return journal.Sentinels.Validate()
}
func (s *HelperState) journalPath(id string) string {
	return filepath.Join(s.dir, JournalsDirName, id+".json")
}
func (s *HelperState) SaveJournal(journal OperationJournal) error {
	if err := journal.Validate(); err != nil {
		return err
	}
	document := journalDocument{SchemaVersion: HelperStateVersion, OperationJournal: journal}
	return writeStateJSON(s.journalPath(journal.ID), document)
}
func (s *HelperState) loadJournal(path, expectedID string) (OperationJournal, error) {
	var document journalDocument
	found, err := readStateJSON(path, &document)
	if err != nil {
		return OperationJournal{}, err
	}
	if !found {
		return OperationJournal{}, fmt.Errorf("%w: journal %s", ErrStateNotFound, expectedID)
	}
	if document.SchemaVersion != HelperStateVersion || document.Validate() != nil || document.ID != expectedID {
		return OperationJournal{}, fmt.Errorf("%w: invalid journal %s", ErrStateCorrupt, expectedID)
	}
	return document.OperationJournal, nil
}
func (s *HelperState) LoadJournal(id string) (OperationJournal, error) {
	if !stateIDPattern.MatchString(id) {
		return OperationJournal{}, fmt.Errorf("%w: invalid journal id", ErrStateInvalid)
	}
	return s.loadJournal(s.journalPath(id), id)
}
func (s *HelperState) RemoveJournal(id string) error {
	if !stateIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid journal id", ErrStateInvalid)
	}
	return removeStatePath(s.journalPath(id), "journal "+id)
}
func (s *HelperState) RecoverJournals() ([]OperationJournal, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, JournalsDirName))
	if err != nil {
		return nil, fmt.Errorf("listing journals: %w", err)
	}
	pending := make([]OperationJournal, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		path := s.journalPath(id)
		journal, err := s.loadJournal(path, id)
		if err != nil {
			return nil, err
		}
		if journal.Phase == JournalCommitted || journal.Phase == JournalRolledBack {
			if err := removeStatePath(path, "terminal journal "+id); err != nil {
				return nil, err
			}
			continue
		}
		pending = append(pending, journal)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	return pending, nil
}
