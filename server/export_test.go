package server

import "time"

// RawSetSettingForTest writes a settings value without validation, to prove that a damaged value
// is never used. It is compiled only into tests, so no handler or production code can call it.
func (s *Store) RawSetSettingForTest(key, valueJSON string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value_json, updated_at) VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, key, valueJSON, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// RawSettingForTest reads a settings value as it is stored.
func (s *Store) RawSettingForTest(key string) (string, bool) { return s.getSetting(key) }

// StoreContentForTest puts content into a project as another version may have left it.
func (s *Store) StoreContentForTest(id, content string) error {
	_, err := s.db.Exec(`UPDATE projects SET content_json = ? WHERE session_id = ?`, content, id)
	return err
}

// SetTrafficRetryForTest makes a test wait less for an environment that is not there.
func SetTrafficRetryForTest(d time.Duration) (undo func()) {
	was := trafficRetry
	trafficRetry = d
	return func() { trafficRetry = was }
}
