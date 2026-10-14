package server

import "context"

// codePrivacyStateForTest exposes the private state builder to the external test package.
func (s *Store) CodePrivacyStateForTest(ctx context.Context, sessionID string) (CodePrivacyState, error) {
	return s.codePrivacyState(ctx, sessionID)
}
