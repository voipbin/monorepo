package streaming

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
)

func Test_ClaimSayFailure(t *testing.T) {
	idA := uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000a1")
	idB := uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000b2")

	s := &Streaming{}

	// a uuid.Nil message has no identity: every failure is a new one
	for i := 0; i < 3; i++ {
		if !s.ClaimSayFailure() {
			t.Errorf("Wrong match. nil message, call %d. expect: true, got: false", i)
		}
	}

	s.SetMessageID(idA)
	if !s.ClaimSayFailure() {
		t.Errorf("Wrong match. first failure of message A. expect: true, got: false")
	}
	if s.ClaimSayFailure() {
		t.Errorf("Wrong match. second failure of message A. expect: false, got: true")
	}

	s.SetMessageID(idB)
	if !s.ClaimSayFailure() {
		t.Errorf("Wrong match. first failure of message B. expect: true, got: false")
	}
	if s.ClaimSayFailure() {
		t.Errorf("Wrong match. second failure of message B. expect: false, got: true")
	}

	// back to a nil message (SayStop): failures count again
	s.SetMessageID(uuid.Nil)
	for i := 0; i < 2; i++ {
		if !s.ClaimSayFailure() {
			t.Errorf("Wrong match. nil message after SayStop, call %d. expect: true, got: false", i)
		}
	}

	// only the last claimed message is remembered
	s.SetMessageID(idA)
	if !s.ClaimSayFailure() {
		t.Errorf("Wrong match. message A again after B. expect: true, got: false")
	}
}

func Test_ClaimSayFailure_concurrent(t *testing.T) {
	s := &Streaming{}
	s.SetMessageID(uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000c3"))

	var claimed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.ClaimSayFailure() {
				claimed.Add(1)
			}
			_ = s.GetMessageID()
		}()
	}
	wg.Wait()

	if claimed.Load() != 1 {
		t.Errorf("Wrong match. expect: exactly one claim, got: %d", claimed.Load())
	}
}

func Test_GetSetMessageID(t *testing.T) {
	id := uuid.FromStringOrNil("6b2d41ae-0000-4000-8000-0000000000d4")
	s := &Streaming{}

	if got := s.GetMessageID(); got != uuid.Nil {
		t.Errorf("Wrong match. expect: nil, got: %s", got)
	}

	s.SetMessageID(id)
	if got := s.GetMessageID(); got != id || s.MessageID != id {
		t.Errorf("Wrong match. expect: %s, got: %s", id, got)
	}
}
