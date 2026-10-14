package server

import "time"

// RawSetSettingForTest writes a settings value without validation, to prove that a damaged value
// is never used. It is compiled only into tests, so no handler or production code can call it.
func (s *Store) RawSetSettingForTest(key, valueJSON string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, key, valueJSON, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
