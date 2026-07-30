package uow_test

import (
	"context"
	"database/sql"
	"errors"

	uow "github.com/callmemars1/go-uow/v2"
)

// repoRegistry stands in for a real registry: the tests only need to see that
// the very value the factory produced is what the action receives.
type repoRegistry struct {
	name string
}

// fakeUOW is a programmable uow.UOW used to drive RunTx* through paths a real
// database makes hard to reach on demand (a failing rollback, a failing commit).
type fakeUOW struct {
	registry repoRegistry

	beginErr    error
	commitErr   error
	rollbackErr error

	begins    int
	commits   int
	rollbacks int
	closes    int
}

func (u *fakeUOW) MustRepoRegistry() repoRegistry {
	return u.registry
}

func (u *fakeUOW) Begin(_ context.Context, _ *sql.TxOptions) error {
	u.begins++
	return u.beginErr
}

func (u *fakeUOW) Commit(_ context.Context) error {
	u.commits++
	return u.commitErr
}

func (u *fakeUOW) Rollback(_ context.Context) error {
	u.rollbacks++
	return u.rollbackErr
}

func (u *fakeUOW) Close() {
	u.closes++
}

// fakeFactory hands out pre-built fakeUOWs, one per NewUOW call, so a test can
// assert how many transactions a helper started.
type fakeFactory struct {
	newUOWErr error
	uows      []*fakeUOW

	news int
}

func newFakeFactory(uows ...*fakeUOW) *fakeFactory {
	return &fakeFactory{uows: uows}
}

func (f *fakeFactory) NewUOW(_ context.Context) (uow.UOW[repoRegistry], error) {
	f.news++
	if f.newUOWErr != nil {
		return nil, f.newUOWErr
	}

	if f.news > len(f.uows) {
		return nil, errors.New("fakeFactory: more UOWs requested than prepared")
	}

	return f.uows[f.news-1], nil
}
