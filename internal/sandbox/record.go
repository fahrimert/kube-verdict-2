package sandbox

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const recordFile = "owner.json"

// ErrNotOwned means there is no valid proof that this tool created the cluster.
var ErrNotOwned = errors.New("no ownership record")

var (
	runIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
	// namePattern is for clusters that stay until someone deletes them. A name
	// starts with a letter and so never looks like a run ID.
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,29}$`)
)

// record proves that a cluster belongs to a run.
type record struct {
	RunID     string    `json:"runID"`
	Cluster   string    `json:"cluster"`
	NodeImage string    `json:"nodeImage"`
	CreatedAt time.Time `json:"createdAt"`
	DeletedAt time.Time `json:"deletedAt,omitzero"`
}

// NewRunID returns a sortable ID that is unique to one run.
func NewRunID(now time.Time) string {
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix) // never fails, see crypto/rand
	return fmt.Sprintf("%s-%x", now.UTC().Format("20060102-150405"), suffix)
}

// validateRunID accepts run IDs and names. It also keeps them from escaping the
// runs directory.
func validateRunID(runID string) error {
	if !runIDPattern.MatchString(runID) && !namePattern.MatchString(runID) {
		return fmt.Errorf("invalid run ID or name %q", runID)
	}
	return nil
}

// ClusterName returns the name of the test cluster that belongs to a run.
func ClusterName(runID string) string { return clusterPrefix + runID }

func writeNewRecord(cfg Config, runID string) error {
	if err := os.MkdirAll(cfg.RunsDir, 0o700); err != nil {
		return fmt.Errorf("create runs directory: %w", err)
	}
	// Mkdir fails if the run already exists, so a run ID is never reused. A name
	// is free again once its cluster was deleted.
	err := os.Mkdir(cfg.runDir(runID), 0o700)
	if errors.Is(err, os.ErrExist) && namePattern.MatchString(runID) {
		exists, recordErr := Recorded(cfg, runID)
		if recordErr != nil {
			return recordErr
		}
		if !exists {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("create run directory: %w", err)
	}
	return saveRecord(cfg, record{
		RunID:     runID,
		Cluster:   ClusterName(runID),
		NodeImage: NodeImage,
		CreatedAt: time.Now().UTC(),
	})
}

func readRecord(cfg Config, runID string) (record, error) {
	var r record
	data, err := os.ReadFile(filepath.Join(cfg.runDir(runID), recordFile))
	if errors.Is(err, os.ErrNotExist) {
		return r, fmt.Errorf("run %s: %w", runID, ErrNotOwned)
	}
	if err != nil {
		return r, fmt.Errorf("read ownership record: %w", err)
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return r, fmt.Errorf("run %s: %w: %w", runID, ErrNotOwned, err)
	}
	if r.RunID != runID || r.Cluster != ClusterName(runID) {
		return r, fmt.Errorf("run %s: %w: the record names run %q and cluster %q", runID, ErrNotOwned, r.RunID, r.Cluster)
	}
	return r, nil
}

// Recorded reports whether this tool created a cluster for runID that was not
// confirmed as deleted.
func Recorded(cfg Config, runID string) (bool, error) {
	if err := validateRunID(runID); err != nil {
		return false, err
	}
	r, err := readRecord(cfg, runID)
	if errors.Is(err, ErrNotOwned) {
		return false, nil
	}
	return err == nil && r.DeletedAt.IsZero(), err
}

func markDeleted(cfg Config, runID string) error {
	r, err := readRecord(cfg, runID)
	if err != nil || !r.DeletedAt.IsZero() {
		return err
	}
	r.DeletedAt = time.Now().UTC()
	return saveRecord(cfg, r)
}

// saveRecord replaces the file in one step, so a crash cannot leave half of it.
func saveRecord(cfg Config, r record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ownership record: %w", err)
	}
	path := filepath.Join(cfg.runDir(r.RunID), recordFile)
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write ownership record: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("write ownership record: %w", err)
	}
	return nil
}

// Leftovers returns the runs whose cluster was never confirmed as deleted. It
// leaves out named clusters, which are meant to stay.
func Leftovers(cfg Config) ([]string, error) {
	entries, err := os.ReadDir(cfg.RunsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	var runs []string
	for _, entry := range entries {
		if !runIDPattern.MatchString(entry.Name()) {
			continue
		}
		r, err := readRecord(cfg, entry.Name())
		if errors.Is(err, ErrNotOwned) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.DeletedAt.IsZero() {
			runs = append(runs, r.RunID)
		}
	}
	return runs, nil
}
