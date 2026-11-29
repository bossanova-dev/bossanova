package cron

import "context"

func (f *fakeSessionStore) MarkResurrected(_ context.Context, _ string) (bool, error) {
	panic("not used")
}
