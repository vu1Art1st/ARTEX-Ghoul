package resource

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Record is one append-only journal event. Each record carries a full snapshot
// of the touched entity so replay is deterministic and idempotent.
type Record struct {
	Seq        int64           `json:"seq"`
	Time       time.Time       `json:"ts"`
	Event      string          `json:"event"` // resource | revocation | action | budget
	Resource   *Resource       `json:"resource,omitempty"`
	Revocation *Revocation     `json:"revocation,omitempty"`
	Action     *Action         `json:"action,omitempty"`
	Budget     *BudgetSnapshot `json:"budget,omitempty"`
}

// Store persists journal records. FileStore is the production implementation;
// tests may wrap it to inject write failures.
type Store interface {
	Append(Record) error
	Load() ([]Record, error)
}

// FileStore is an append-only, fsynced JSON-lines journal.
type FileStore struct {
	mu   sync.Mutex
	path string
	file *os.File
}

// NewFileStore opens or creates the journal at path.
func NewFileStore(path string) (*FileStore, error) {
	path = filepath.Clean(path)
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create journal dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open journal: %w", err)
	}
	return &FileStore{path: path, file: f}, nil
}

// Close releases the journal file handle.
func (s *FileStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// Append writes one JSON line and fsyncs it.
func (s *FileStore) Append(rec Record) error {
	if s == nil {
		return fmt.Errorf("nil file store")
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return fmt.Errorf("journal is closed")
	}
	if _, err := s.file.Write(data); err != nil {
		return err
	}
	return s.file.Sync()
}

// Load replays all complete records. A partial trailing line (interrupted
// write before fsync) is ignored; corruption in the middle is an error.
func (s *FileStore) Load() ([]Record, error) {
	if s == nil {
		return nil, fmt.Errorf("nil file store")
	}
	s.mu.Lock()
	path := s.path
	s.mu.Unlock()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(data, []byte{'\n'})
	out := make([]Record, 0, len(lines))
	for i, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(trimmed, &rec); err != nil {
			// Only the final unterminated line may be a torn write.
			if i == len(lines)-1 {
				break
			}
			return nil, fmt.Errorf("journal line %d: %w", i+1, err)
		}
		out = append(out, rec)
	}
	return out, nil
}

// memoryStore is used when no path/store is supplied.
type memoryStore struct {
	mu      sync.Mutex
	records []Record
}

func (s *memoryStore) Append(rec Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, rec)
	return nil
}

func (s *memoryStore) Load() ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Record, len(s.records))
	copy(out, s.records)
	return out, nil
}

// ReadJournal is a small helper for tests/audits to inspect the ordered events.
func ReadJournal(path string) ([]Record, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Record
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("journal line: %w", err)
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
