package server

// Stored records of the local lab's runs (PC-176). The report's local-run section is a projection of
// what was stored, so every journey run, fault test and load test is kept under an ID of its own,
// and the evidence recorded against a hypothesis names the record it came from.

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// LocalRecord is one stored run.
type LocalRecord struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"` // journey | fault | load
	At      time.Time       `json:"at"`
	Payload json.RawMessage `json:"payload"`
}

const localRecsKey = "localrecs:"

var recordPrefix = map[string]string{"journey": "jr", "fault": "ft", "load": "ld"}

func (s *Store) loadLocalRecords(sessionID string) []LocalRecord {
	var out []LocalRecord
	if raw, ok := s.getSetting(localRecsKey + sessionID); ok {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

// AddLocalRecord stores payload as a new record of kind and returns its ID (jr1, ft2, ld3...).
func (s *Store) AddLocalRecord(sessionID, kind string, payload any) (string, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	s.recMu.Lock()
	defer s.recMu.Unlock()
	recs := s.loadLocalRecords(sessionID)
	n := 1
	for _, r := range recs {
		if r.Kind == kind {
			if k, err := strconv.Atoi(strings.TrimPrefix(r.ID, recordPrefix[kind])); err == nil && k >= n {
				n = k + 1
			}
		}
	}
	id := recordPrefix[kind] + strconv.Itoa(n)
	recs = append(recs, LocalRecord{ID: id, Kind: kind, At: time.Now().UTC(), Payload: b})
	out, _ := json.Marshal(recs)
	return id, s.putSetting(localRecsKey+sessionID, string(out))
}

// LocalRecords returns a session's stored runs of one kind, oldest first.
func (s *Store) LocalRecords(sessionID, kind string) []LocalRecord {
	s.recMu.Lock()
	defer s.recMu.Unlock()
	var out []LocalRecord
	for _, r := range s.loadLocalRecords(sessionID) {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}
