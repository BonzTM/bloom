package testutil

import (
	"context"
	"sync"
)

// UserLocks serializes work per media user inside one test process.
type UserLocks struct {
	mu    sync.Mutex
	users map[string]*sync.Mutex
}

// NewUserLocks returns an in-memory lock set.
func NewUserLocks() *UserLocks { return &UserLocks{users: make(map[string]*sync.Mutex)} }

// Do runs work while no other caller holds the same user.
func (l *UserLocks) Do(ctx context.Context, serverID, userID string, work func(context.Context) error) error {
	l.mu.Lock()
	key := serverID + "/" + userID
	user := l.users[key]
	if user == nil {
		user = &sync.Mutex{}
		l.users[key] = user
	}
	l.mu.Unlock()
	user.Lock()
	defer user.Unlock()
	return work(ctx)
}
