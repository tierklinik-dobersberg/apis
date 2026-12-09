package mailsync

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tierklinik-dobersberg/mailbox"
)

type memStore struct {
	states map[string]State
}

func (m *memStore) LoadState(_ context.Context, name string) (*State, error) {
	s, ok := m.states[name]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

func (m *memStore) SaveState(_ context.Context, s State) error {
	m.states[s.Name] = s
	return nil
}

func mails(responses ...mailbox.Response) <-chan mailbox.Response {
	ch := make(chan mailbox.Response, len(responses))
	for _, r := range responses {
		ch <- r
	}
	close(ch)
	return ch
}

func mail(uid uint32) mailbox.Response {
	return mailbox.Response{EMail: &mailbox.EMail{UID: uid}}
}

func newTestSyncer(t *testing.T) (*Syncer, *memStore, *[]uint32) {
	t.Helper()

	store := &memStore{states: map[string]State{}}
	mng, err := NewManager(context.Background(), store)
	require.NoError(t, err)

	s, err := mng.NewSyncer(context.Background(), "test", 0, nil)
	require.NoError(t, err)

	var handled []uint32
	s.OnMessage(MessageHandlerFunc(func(_ context.Context, m *mailbox.EMail) {
		handled = append(handled, m.UID)
	}))

	return s, store, &handled
}

func TestProcessMailsHandlesFirstUID(t *testing.T) {
	s, store, handled := newTestSyncer(t)

	count := s.processMails(context.Background(), 42, mails(mail(1), mail(2), mail(3)))

	assert.Equal(t, 3, count)
	assert.Equal(t, []uint32{1, 2, 3}, *handled)
	assert.Equal(t, uint32(3), store.states["test"].LastUIDFetched)
	assert.Equal(t, uint32(42), store.states["test"].UIDValidity)
}

func TestProcessMailsSkipsAlreadyProcessed(t *testing.T) {
	s, _, handled := newTestSyncer(t)
	s.state.LastUIDFetched = 5

	// IMAP returns the last message for "6:*" even if it is already known.
	count := s.processMails(context.Background(), 1, mails(mail(5)))
	assert.Equal(t, 0, count)
	assert.Empty(t, *handled)

	count = s.processMails(context.Background(), 1, mails(mail(6)))
	assert.Equal(t, 1, count)
	assert.Equal(t, []uint32{6}, *handled)
}

func TestProcessMailsErrorDoesNotPanic(t *testing.T) {
	s, store, handled := newTestSyncer(t)

	var count int
	require.NotPanics(t, func() {
		count = s.processMails(context.Background(), 1, mails(
			mail(1),
			mailbox.Response{Err: errors.New("broken mail")},
			mail(3),
		))
	})

	assert.Equal(t, 2, count)
	assert.Equal(t, []uint32{1, 3}, *handled)
	assert.Equal(t, uint32(3), store.states["test"].LastUIDFetched)
}

func TestProcessMailsWithoutHandler(t *testing.T) {
	store := &memStore{states: map[string]State{}}
	s := &Syncer{syncState: store, state: State{Name: "test"}}

	require.NotPanics(t, func() {
		s.processMails(context.Background(), 1, mails(mail(1)))
	})
	assert.Equal(t, uint32(1), store.states["test"].LastUIDFetched)
}
