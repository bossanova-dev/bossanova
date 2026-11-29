package status

import "context"

func (m *mockSessionStore) MarkResurrected(_ context.Context, _ string) (bool, error) {
	return false, nil
}
