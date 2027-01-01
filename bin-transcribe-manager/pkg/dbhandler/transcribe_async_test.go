package dbhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/pkg/cachehandler"
)

func newAsyncTestHandler(t *testing.T) (DBHandler, func(tr *transcribe.Transcribe)) {
	mc := gomock.NewController(t)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().TranscribeSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockCache.EXPECT().TranscribeGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("miss")).AnyTimes()

	h := &handler{utilHandler: utilhandler.NewUtilHandler(), db: dbTest, cache: mockCache}

	return h, func(tr *transcribe.Transcribe) {
		if err := h.TranscribeCreate(context.Background(), tr); err != nil {
			t.Fatalf("could not create: %v", err)
		}
		time.Sleep(time.Millisecond) // distinct tm_create
	}
}

func newAsyncTestTranscribe(customerID, referenceID uuid.UUID, status transcribe.Status) *transcribe.Transcribe {
	return &transcribe.Transcribe{
		Identity:      commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: customerID},
		ReferenceType: transcribe.ReferenceTypeRecording,
		ReferenceID:   referenceID,
		Status:        status,
		Language:      "en-US",
	}
}

// the existing transcribe of a request belongs to the same customer and is not failed or deleted.
// This runs the real SQL.
func Test_TranscribeGetByCustomerIDAndReferenceIDAndLanguage(t *testing.T) {
	ctx := context.Background()
	h, create := newAsyncTestHandler(t)

	customerID := uuid.Must(uuid.NewV4())
	referenceID := uuid.Must(uuid.NewV4())

	get := func(customer uuid.UUID) (*transcribe.Transcribe, error) {
		return h.TranscribeGetByCustomerIDAndReferenceIDAndLanguage(ctx, customer, referenceID, "en-US")
	}

	// the system owned transcribe of an AI summary uses the nil customer id
	system := newAsyncTestTranscribe(uuid.Nil, referenceID, transcribe.StatusDone)
	create(system)
	if res, err := get(customerID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: not found, got: %v and %v", res, err)
	}
	if res, err := get(uuid.Nil); err != nil || res.ID != system.ID {
		t.Errorf("Wrong match. expect: the system transcribe, got: %v and %v", res, err)
	}

	done := newAsyncTestTranscribe(customerID, referenceID, transcribe.StatusDone)
	create(done)
	create(newAsyncTestTranscribe(customerID, referenceID, transcribe.StatusFailed))
	deleted := newAsyncTestTranscribe(customerID, referenceID, transcribe.StatusDone)
	create(deleted)
	if err := h.TranscribeDelete(ctx, deleted.ID); err != nil {
		t.Fatalf("could not delete: %v", err)
	}

	res, err := get(customerID)
	if err != nil || res.ID != done.ID {
		t.Errorf("Wrong match. expect: %s, got: %v and %v", done.ID, res, err)
	}
}

// only a progressing, not deleted transcribe changes its status, and only once. This runs the real SQL.
func Test_TranscribeUpdateStatusIfProgressing(t *testing.T) {
	ctx := context.Background()
	h, create := newAsyncTestHandler(t)

	tr := newAsyncTestTranscribe(uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), transcribe.StatusProgressing)
	create(tr)
	deleted := newAsyncTestTranscribe(uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), transcribe.StatusProgressing)
	create(deleted)
	if err := h.TranscribeDelete(ctx, deleted.ID); err != nil {
		t.Fatalf("could not delete: %v", err)
	}

	for _, tt := range []struct {
		name   string
		id     uuid.UUID
		status transcribe.Status
		expect bool
	}{
		{"progressing", tr.ID, transcribe.StatusFailed, true},
		{"already failed", tr.ID, transcribe.StatusDone, false},
		{"deleted", deleted.ID, transcribe.StatusDone, false},
		{"unknown", uuid.Must(uuid.NewV4()), transcribe.StatusDone, false},
	} {
		changed, err := h.TranscribeUpdateStatusIfProgressing(ctx, tt.id, tt.status)
		if err != nil || changed != tt.expect {
			t.Errorf("%s: wrong match. expect: %v, got: %v and %v", tt.name, tt.expect, changed, err)
		}
	}

	res, err := h.TranscribeGetWithoutCache(ctx, tr.ID)
	if err != nil || res.Status != transcribe.StatusFailed {
		t.Errorf("Wrong match. expect: failed, got: %v and %v", res, err)
	}
	res, err = h.TranscribeGetWithoutCache(ctx, deleted.ID)
	if err != nil || res.Status != transcribe.StatusProgressing {
		t.Errorf("Wrong match. expect: progressing, got: %v and %v", res, err)
	}
}

// the sweep reads the old progressing recording transcribes, and a new recording transcribe carries
// the tm_update mark. This runs the real SQL.
func Test_TranscribeList_staleRecording(t *testing.T) {
	ctx := context.Background()
	h, create := newAsyncTestHandler(t)
	util := utilhandler.NewUtilHandler()

	recording := newAsyncTestTranscribe(uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), transcribe.StatusProgressing)
	create(recording)
	call := newAsyncTestTranscribe(recording.CustomerID, uuid.Must(uuid.NewV4()), transcribe.StatusProgressing)
	call.ReferenceType = transcribe.ReferenceTypeCall
	create(call)

	res, err := h.TranscribeGetWithoutCache(ctx, recording.ID)
	if err != nil || res.TMUpdate == nil || !res.TMUpdate.Equal(*res.TMCreate) {
		t.Errorf("Wrong match. expect: tm_update equal to tm_create, got: %v and %v", res, err)
	}
	res, err = h.TranscribeGetWithoutCache(ctx, call.ID)
	if err != nil || res.TMUpdate != nil {
		t.Errorf("Wrong match. expect: no tm_update, got: %v and %v", res, err)
	}

	filters := func() map[transcribe.Field]any {
		return map[transcribe.Field]any{
			transcribe.FieldCustomerID:    recording.CustomerID,
			transcribe.FieldReferenceType: transcribe.ReferenceTypeRecording,
			transcribe.FieldStatus:        transcribe.StatusProgressing,
			transcribe.FieldDeleted:       false,
		}
	}

	// sqlite compares the times as strings, so the limits are days apart here
	stale, err := h.TranscribeList(ctx, 100, util.TimeGetCurTimeAdd(-48*time.Hour), filters())
	if err != nil || len(stale) != 0 {
		t.Errorf("Wrong match. expect: nothing older than the limit, got: %v and %v", stale, err)
	}
	stale, err = h.TranscribeList(ctx, 100, util.TimeGetCurTimeAdd(48*time.Hour), filters())
	if err != nil || len(stale) != 1 || stale[0].ID != recording.ID {
		t.Errorf("Wrong match. expect: the recording transcribe, got: %v and %v", stale, err)
	}
}

// a row that cannot be read is an error, not a missing transcribe.
func Test_TranscribeGetByCustomerIDAndReferenceIDAndLanguage_scanError(t *testing.T) {
	db := newPrivateTestDB(t)
	customerID := uuid.Must(uuid.NewV4())
	referenceID := uuid.Must(uuid.NewV4())
	// the id is 3 bytes long, so the row cannot be scanned into a uuid
	if _, err := db.Exec(`insert into transcribe_transcribes(id, customer_id, reference_id, language, status, tm_create) values (?, ?, ?, 'en-US', 'done', '2023-01-03 21:35:02.000000')`, []byte{1, 2, 3}, customerID.Bytes(), referenceID.Bytes()); err != nil {
		t.Fatalf("could not insert the row. err: %v", err)
	}
	h, _, _ := newBranchesHandler(t, db)

	_, err := h.TranscribeGetByCustomerIDAndReferenceIDAndLanguage(context.Background(), customerID, referenceID, "en-US")
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: scan error, got: %v", err)
	}
}
