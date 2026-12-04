package dbhandler

import (
	"context"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

func timePtr(t time.Time) *time.Time {
	return &t
}

// newTestHandler returns a handler on the shared test database with a mocked util handler.
func newTestHandler(t *testing.T) (*handler, *utilhandler.MockUtilHandler) {
	t.Helper()

	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	h := &handler{
		utilHandler: mockUtil,
		db:          dbTest,
	}

	return h, mockUtil
}

// testInterpret returns an interpret that fills every stored field with a distinct value.
// The ids are derived from the seed, so the tests of one database do not collide.
func testInterpret(seed string, customerID uuid.UUID, status interpret.Status) *interpret.Interpret {
	// the seed is 12 digits, the last 8 are used so that the last uuid group is 12 digits
	id := func(n string) uuid.UUID {
		return uuid.FromStringOrNil("b0000000-0000-4000-8000-" + seed[4:] + n)
	}

	return &interpret.Interpret{
		Identity: commonidentity.Identity{
			ID:         id("0001"),
			CustomerID: customerID,
		},
		ActiveflowID:           id("0002"),
		ConfbridgeID:           id("0003"),
		OriginCallID:           id("0004"),
		PeerCallID:             id("0005"),
		OriginLanguage:         "en-US",
		PeerLanguage:           "es-ES",
		KeepOriginalAudio:      true,
		OriginalAttenuationDB:  12,
		Provider:               "elevenlabs",
		OriginVoiceID:          "voice-origin",
		PeerVoiceID:            "voice-peer",
		Status:                 status,
		EndReason:              interpret.EndReasonNone,
		ErrorMessage:           "",
		OriginTranscribeID:     id("0006"),
		PeerTranscribeID:       id("0007"),
		OriginSpeakingID:       id("0008"),
		PeerSpeakingID:         id("0009"),
		OriginSpeakingPod:      "pod-a",
		PeerSpeakingPod:        "pod-b",
		TranscribeGeneration:   2,
		TMRotate:               timePtr(time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)),
		OriginPrevTranscribeID: id("0010"),
		PeerPrevTranscribeID:   id("0011"),
		UtteranceCount:         3,
		TranslateInChars:       40,
		TranslateOutChars:      50,
		TTSChars:               60,
		TMStart:                timePtr(time.Date(2023, time.February, 15, 3, 30, 0, 0, time.UTC)),
	}
}

// seedCustomer returns a customer id that is unique to the seed.
func seedCustomer(seed string) uuid.UUID {
	return uuid.FromStringOrNil("c0000000-0000-4000-8000-" + seed[4:] + "0000")
}

// mustCreate inserts the interpret with the given creation time.
func mustCreate(t *testing.T, h *handler, mockUtil *utilhandler.MockUtilHandler, i *interpret.Interpret, now time.Time) {
	t.Helper()

	mockUtil.EXPECT().TimeNow().Return(timePtr(now))
	if err := h.InterpretCreate(context.Background(), i); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_InterpretCreateGet(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	now := time.Date(2023, time.February, 15, 3, 22, 17, 994000000, time.UTC)
	data := testInterpret("000000000100", seedCustomer("000000000100"), interpret.StatusProgressing)

	mustCreate(t, h, mockUtil, data, now)

	res, err := h.InterpretGet(ctx, data.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := testInterpret("000000000100", seedCustomer("000000000100"), interpret.StatusProgressing)
	expect.TMCreate = timePtr(now)
	expect.TMUpdate = timePtr(now)

	if !equalInterpret(expect, res) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", expect, res)
	}
}

func Test_InterpretCreateGet_minimal(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	now := time.Date(2023, time.February, 15, 3, 22, 17, 0, time.UTC)
	data := &interpret.Interpret{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("b0000000-0000-4000-8000-000000000101"),
			CustomerID: seedCustomer("000000000101"),
		},
		Status: interpret.StatusInitiating,
	}
	mustCreate(t, h, mockUtil, data, now)

	res, err := h.InterpretGet(ctx, data.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// optional ids are stored as NULL and come back as the nil uuid, nullable times stay nil
	if res.Status != interpret.StatusInitiating || res.TMRotate != nil || res.TMStart != nil || res.TMEnd != nil || res.TMDelete != nil {
		t.Errorf("Wrong match. got: %+v", res)
	}
	if res.TMCreate == nil || !res.TMCreate.Equal(now) || res.TMUpdate == nil || !res.TMUpdate.Equal(now) {
		t.Errorf("Wrong match. tm_create and tm_update must be the creation time. got: %+v", res)
	}
}

func Test_InterpretGet_notFound(t *testing.T) {
	h, _ := newTestHandler(t)

	_, err := h.InterpretGet(context.Background(), uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000009ff"))
	if err != ErrNotFound {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}
}

func Test_InterpretList(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000000000200")
	otherCustomerID := seedCustomer("000000000201")

	// three rows of the customer on three days, one of another customer
	a := testInterpret("000000000210", customerID, interpret.StatusProgressing)
	b := testInterpret("000000000211", customerID, interpret.StatusEnded)
	c := testInterpret("000000000212", customerID, interpret.StatusProgressing)
	d := testInterpret("000000000213", otherCustomerID, interpret.StatusProgressing)
	mustCreate(t, h, mockUtil, a, time.Date(2023, time.February, 10, 0, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, b, time.Date(2023, time.February, 11, 0, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, c, time.Date(2023, time.February, 12, 0, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, d, time.Date(2023, time.February, 12, 0, 0, 0, 0, time.UTC))

	// a soft deleted row is hidden by the deleted filter
	mockUtil.EXPECT().TimeNow().Return(timePtr(time.Date(2023, time.February, 13, 0, 0, 0, 0, time.UTC)))
	if err := h.InterpretDelete(ctx, c.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	tests := []struct {
		name    string
		size    uint64
		token   string
		filters map[interpret.Field]any
		expect  []uuid.UUID
	}{
		{"customer, not deleted, newest first", 10, "", map[interpret.Field]any{interpret.FieldCustomerID: customerID, interpret.FieldDeleted: false}, []uuid.UUID{b.ID, a.ID}},
		{"customer, deleted included", 10, "", map[interpret.Field]any{interpret.FieldCustomerID: customerID}, []uuid.UUID{c.ID, b.ID, a.ID}},
		{"status filter", 10, "", map[interpret.Field]any{interpret.FieldCustomerID: customerID, interpret.FieldStatus: interpret.StatusEnded}, []uuid.UUID{b.ID}},
		{"origin call filter", 10, "", map[interpret.Field]any{interpret.FieldOriginCallID: a.OriginCallID}, []uuid.UUID{a.ID}},
		{"size", 1, "", map[interpret.Field]any{interpret.FieldCustomerID: customerID}, []uuid.UUID{c.ID}},
		{"token", 10, "2023-02-12", map[interpret.Field]any{interpret.FieldCustomerID: customerID}, []uuid.UUID{b.ID, a.ID}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.NewUtilHandler().TimeGetCurTime()).AnyTimes()

			res, err := h.InterpretList(ctx, tt.size, tt.token, tt.filters)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			ids := []uuid.UUID{}
			for _, r := range res {
				ids = append(ids, r.ID)
			}
			if len(ids) != len(tt.expect) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expect, ids)
			}
			for i := range ids {
				if ids[i] != tt.expect[i] {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, ids)
				}
			}
		})
	}
}

func Test_InterpretUpdate(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	data := testInterpret("000000000300", seedCustomer("000000000300"), interpret.StatusStarting)
	mustCreate(t, h, mockUtil, data, time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC))

	newSpeaking := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000003aa")
	fields := map[interpret.Field]any{
		interpret.FieldOriginSpeakingID:    newSpeaking,
		interpret.FieldOriginSpeakingPodID: "pod-z",
		interpret.FieldErrorMessage:        "volume failed",
		interpret.FieldKeepOriginalAudio:   false,
	}

	updateTime := time.Date(2023, time.February, 15, 3, 5, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(timePtr(updateTime))
	if err := h.InterpretUpdate(ctx, data.ID, fields); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if _, ok := fields[interpret.FieldTMUpdate]; ok {
		t.Errorf("Wrong match. the map of the caller must not be changed")
	}

	res, err := h.InterpretGet(ctx, data.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.OriginSpeakingID != newSpeaking || res.OriginSpeakingPod != "pod-z" || res.ErrorMessage != "volume failed" || res.KeepOriginalAudio {
		t.Errorf("Wrong match. got: %+v", res)
	}
	if res.TMUpdate == nil || !res.TMUpdate.Equal(updateTime) {
		t.Errorf("Wrong match. expect tm_update: %v, got: %v", updateTime, res.TMUpdate)
	}
	// untouched fields stay
	if res.PeerSpeakingID != data.PeerSpeakingID || res.Status != interpret.StatusStarting {
		t.Errorf("Wrong match. got: %+v", res)
	}

	// no field is no statement (the mock has no TimeNow expectation left)
	if err := h.InterpretUpdate(ctx, data.ID, nil); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_InterpretCountActiveByCustomer(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000000000400")
	now := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)

	statuses := []interpret.Status{
		interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing, interpret.StatusEnding,
		interpret.StatusEnded, interpret.StatusFailed,
	}
	for i, s := range statuses {
		mustCreate(t, h, mockUtil, testInterpret("00000000041"+string(rune('0'+i)), customerID, s), now)
	}

	// another customer, and a soft deleted active row
	mustCreate(t, h, mockUtil, testInterpret("000000000420", seedCustomer("000000000401"), interpret.StatusProgressing), now)
	deleted := testInterpret("000000000421", customerID, interpret.StatusProgressing)
	mustCreate(t, h, mockUtil, deleted, now)
	mockUtil.EXPECT().TimeNow().Return(timePtr(now))
	if err := h.InterpretDelete(ctx, deleted.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.InterpretCountActiveByCustomer(ctx, customerID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res != 4 {
		t.Errorf("Wrong match. expect: 4, got: %d", res)
	}

	res, err = h.InterpretCountActiveByCustomer(ctx, seedCustomer("0000000004ff"))
	if err != nil || res != 0 {
		t.Errorf("Wrong match. expect: 0, got: %d, err: %v", res, err)
	}
}

func Test_InterpretStatusCAS(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	casTime := time.Date(2023, time.February, 15, 3, 10, 0, 0, time.UTC)

	tests := []struct {
		name string
		seed string

		status    interpret.Status
		from      []interpret.Status
		to        interpret.Status
		endReason interpret.EndReason
		fields    map[interpret.Field]any

		expectWon    bool
		expectStatus interpret.Status
		expectEnd    bool
		expectStart  bool
		expectReason interpret.EndReason
	}{
		{
			name: "win initiating to starting",
			seed: "000000000500", status: interpret.StatusInitiating,
			from: []interpret.Status{interpret.StatusInitiating}, to: interpret.StatusStarting,
			expectWon: true, expectStatus: interpret.StatusStarting,
		},
		{
			name: "win, the status is one of several",
			seed: "000000000501", status: interpret.StatusStarting,
			from: []interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing}, to: interpret.StatusEnding,
			endReason: interpret.EndReasonAPIStop,
			expectWon: true, expectStatus: interpret.StatusEnding, expectReason: interpret.EndReasonAPIStop,
		},
		{
			name: "lose, the status is already moved",
			seed: "000000000502", status: interpret.StatusEnding,
			from: []interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing}, to: interpret.StatusEnding,
			endReason: interpret.EndReasonCallHangup,
			expectWon: false, expectStatus: interpret.StatusEnding, expectReason: interpret.EndReasonNone,
		},
		{
			name: "progressing sets tm_start and the extra fields",
			seed: "000000000503", status: interpret.StatusStarting,
			from: []interpret.Status{interpret.StatusStarting}, to: interpret.StatusProgressing,
			fields:    map[interpret.Field]any{interpret.FieldOriginSpeakingPodID: "pod-new"},
			expectWon: true, expectStatus: interpret.StatusProgressing, expectStart: true,
		},
		{
			name: "ended sets tm_end",
			seed: "000000000504", status: interpret.StatusEnding,
			from: []interpret.Status{interpret.StatusEnding}, to: interpret.StatusEnded,
			expectWon: true, expectStatus: interpret.StatusEnded, expectEnd: true,
		},
		{
			name: "failed sets tm_end and the reason",
			seed: "000000000505", status: interpret.StatusEnding,
			from: []interpret.Status{interpret.StatusEnding}, to: interpret.StatusFailed,
			endReason: interpret.EndReasonStartFailed, fields: map[interpret.Field]any{interpret.FieldErrorMessage: "stage volume"},
			expectWon: true, expectStatus: interpret.StatusFailed, expectEnd: true, expectReason: interpret.EndReasonStartFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := testInterpret(tt.seed, seedCustomer(tt.seed), tt.status)
			data.TMStart = nil
			mustCreate(t, h, mockUtil, data, created)

			mockUtil.EXPECT().TimeNow().Return(timePtr(casTime))
			won, err := h.InterpretStatusCAS(ctx, data.ID, tt.from, tt.to, tt.endReason, tt.fields)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if won != tt.expectWon {
				t.Errorf("Wrong match. expect won: %v, got: %v", tt.expectWon, won)
			}

			res, err := h.InterpretGet(ctx, data.ID)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != tt.expectStatus || res.EndReason != tt.expectReason {
				t.Errorf("Wrong match. expect status: %s, reason: %q, got: %s, %q", tt.expectStatus, tt.expectReason, res.Status, res.EndReason)
			}
			if (res.TMEnd != nil) != tt.expectEnd || (res.TMStart != nil) != tt.expectStart {
				t.Errorf("Wrong match. expect tm_end: %v, tm_start: %v, got: %v, %v", tt.expectEnd, tt.expectStart, res.TMEnd, res.TMStart)
			}

			expectUpdate := created
			if tt.expectWon {
				expectUpdate = casTime
			}
			if !res.TMUpdate.Equal(expectUpdate) {
				t.Errorf("Wrong match. expect tm_update: %v, got: %v", expectUpdate, res.TMUpdate)
			}
			if tt.expectWon && tt.fields != nil {
				if v, ok := tt.fields[interpret.FieldOriginSpeakingPodID]; ok && res.OriginSpeakingPod != v {
					t.Errorf("Wrong match. expect pod: %v, got: %s", v, res.OriginSpeakingPod)
				}
				if v, ok := tt.fields[interpret.FieldErrorMessage]; ok && res.ErrorMessage != v {
					t.Errorf("Wrong match. expect message: %v, got: %s", v, res.ErrorMessage)
				}
			}
		})
	}
}

func Test_InterpretStatusCAS_onlyOneWinner(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	data := testInterpret("000000000510", seedCustomer("000000000510"), interpret.StatusInitiating)
	mustCreate(t, h, mockUtil, data, time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC))

	from := []interpret.Status{interpret.StatusInitiating}
	mockUtil.EXPECT().TimeNow().Return(timePtr(time.Date(2023, time.February, 15, 3, 1, 0, 0, time.UTC))).Times(2)

	first, err := h.InterpretStatusCAS(ctx, data.ID, from, interpret.StatusStarting, interpret.EndReasonNone, nil)
	if err != nil || !first {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", first, err)
	}
	second, err := h.InterpretStatusCAS(ctx, data.ID, from, interpret.StatusStarting, interpret.EndReasonNone, nil)
	if err != nil || second {
		t.Errorf("Wrong match. expect: false, got: %v, err: %v", second, err)
	}

	// an empty from list is refused before any statement
	if _, err := h.InterpretStatusCAS(ctx, data.ID, nil, interpret.StatusStarting, interpret.EndReasonNone, nil); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_InterpretRotateLease(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	now := time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)
	lease := now.Add(15 * time.Second)

	due := testInterpret("000000000600", seedCustomer("000000000600"), interpret.StatusProgressing)
	due.TMRotate = timePtr(now.Add(-time.Second))
	notDue := testInterpret("000000000601", seedCustomer("000000000601"), interpret.StatusProgressing)
	notDue.TMRotate = timePtr(now.Add(time.Minute))
	ending := testInterpret("000000000602", seedCustomer("000000000602"), interpret.StatusEnding)
	ending.TMRotate = timePtr(now.Add(-time.Second))
	noRotate := testInterpret("000000000603", seedCustomer("000000000603"), interpret.StatusProgressing)
	noRotate.TMRotate = nil
	for _, d := range []*interpret.Interpret{due, notDue, ending, noRotate} {
		mustCreate(t, h, mockUtil, d, created)
	}

	// only one of two claims gets the due row
	won, err := h.InterpretRotateLease(ctx, due.ID, now, lease)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	won, err = h.InterpretRotateLease(ctx, due.ID, now, lease.Add(15*time.Second))
	if err != nil || won {
		t.Errorf("Wrong match. the second claim must lose. got: %v, err: %v", won, err)
	}
	res, err := h.InterpretGet(ctx, due.ID)
	if err != nil || res.TMRotate == nil || !res.TMRotate.Equal(lease) {
		t.Errorf("Wrong match. expect tm_rotate: %v, got: %+v, err: %v", lease, res, err)
	}

	// the lease expires: a later claim wins again
	won, err = h.InterpretRotateLease(ctx, due.ID, lease.Add(time.Second), lease.Add(20*time.Second))
	if err != nil || !won {
		t.Errorf("Wrong match. an expired lease must be claimable. got: %v, err: %v", won, err)
	}

	for name, id := range map[string]uuid.UUID{"not due": notDue.ID, "not progressing": ending.ID, "no rotation time": noRotate.ID} {
		won, err := h.InterpretRotateLease(ctx, id, now, lease)
		if err != nil || won {
			t.Errorf("Wrong match. %s must not be claimed. got: %v, err: %v", name, won, err)
		}
	}
}

func Test_InterpretRotateCommit(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	next := time.Date(2023, time.February, 15, 4, 4, 0, 0, time.UTC)

	newID := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000007aa")

	tests := []struct {
		name string
		seed string

		status     interpret.Status
		generation int
		side       interpret.Side

		expectWon bool
		expectErr bool
	}{
		{"origin side", "000000000700", interpret.StatusProgressing, 2, interpret.SideOrigin, true, false},
		{"peer side", "000000000701", interpret.StatusProgressing, 2, interpret.SidePeer, true, false},
		{"another rotation won the generation", "000000000702", interpret.StatusProgressing, 1, interpret.SideOrigin, false, false},
		{"the session started ending", "000000000703", interpret.StatusEnding, 2, interpret.SideOrigin, false, false},
		{"unknown side", "000000000704", interpret.StatusProgressing, 2, interpret.Side("other"), false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := testInterpret(tt.seed, seedCustomer(tt.seed), tt.status) // generation 2
			mustCreate(t, h, mockUtil, data, created)

			prevID := data.OriginTranscribeID
			if tt.side == interpret.SidePeer {
				prevID = data.PeerTranscribeID
			}

			won, err := h.InterpretRotateCommit(ctx, data.ID, tt.generation, tt.side, newID, prevID, next)
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if won != tt.expectWon {
				t.Errorf("Wrong match. expect won: %v, got: %v", tt.expectWon, won)
			}

			res, err := h.InterpretGet(ctx, data.ID)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if !tt.expectWon {
				if res.TranscribeGeneration != 2 || res.OriginTranscribeID != data.OriginTranscribeID || res.PeerTranscribeID != data.PeerTranscribeID {
					t.Errorf("Wrong match. a lost commit must not change the row. got: %+v", res)
				}
				return
			}

			if res.TranscribeGeneration != 3 || res.TMRotate == nil || !res.TMRotate.Equal(next) {
				t.Errorf("Wrong match. got generation: %d, tm_rotate: %v", res.TranscribeGeneration, res.TMRotate)
			}
			switch tt.side {
			case interpret.SideOrigin:
				if res.OriginTranscribeID != newID || res.OriginPrevTranscribeID != prevID || res.PeerTranscribeID != data.PeerTranscribeID || res.PeerPrevTranscribeID != data.PeerPrevTranscribeID {
					t.Errorf("Wrong match. got: %+v", res)
				}
			case interpret.SidePeer:
				if res.PeerTranscribeID != newID || res.PeerPrevTranscribeID != prevID || res.OriginTranscribeID != data.OriginTranscribeID || res.OriginPrevTranscribeID != data.OriginPrevTranscribeID {
					t.Errorf("Wrong match. got: %+v", res)
				}
			}
		})
	}
}

func Test_InterpretReapCandidatesAndClaimStuck(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	// the other tests share the database, so the scan uses a customer-free time window: all the rows of this
	// test are far in the past, the others are listed by id and filtered out below
	old := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2020, time.January, 1, 1, 0, 0, 0, time.UTC)

	stuckEnding := testInterpret("000000000800", seedCustomer("000000000800"), interpret.StatusEnding)
	stuckStarting := testInterpret("000000000801", seedCustomer("000000000801"), interpret.StatusStarting)
	freshEnding := testInterpret("000000000802", seedCustomer("000000000802"), interpret.StatusEnding)
	rotateDue := testInterpret("000000000803", seedCustomer("000000000803"), interpret.StatusProgressing)
	rotateDue.TMRotate = timePtr(old)
	rotateLater := testInterpret("000000000804", seedCustomer("000000000804"), interpret.StatusProgressing)
	rotateLater.TMRotate = timePtr(recent.Add(24 * time.Hour))
	initOld := testInterpret("000000000805", seedCustomer("000000000805"), interpret.StatusInitiating)
	initFresh := testInterpret("000000000806", seedCustomer("000000000806"), interpret.StatusInitiating)
	endedOld := testInterpret("000000000807", seedCustomer("000000000807"), interpret.StatusEnded)

	mustCreate(t, h, mockUtil, stuckEnding, old)
	mustCreate(t, h, mockUtil, stuckStarting, old)
	mustCreate(t, h, mockUtil, freshEnding, recent)
	mustCreate(t, h, mockUtil, rotateDue, old)
	mustCreate(t, h, mockUtil, rotateLater, old)
	mustCreate(t, h, mockUtil, initOld, old)
	mustCreate(t, h, mockUtil, initFresh, recent.Add(time.Hour))
	mustCreate(t, h, mockUtil, endedOld, old)

	// a soft deleted stuck session is still reaped: its media has to be cleaned up
	deletedStuck := testInterpret("000000000808", seedCustomer("000000000808"), interpret.StatusEnding)
	mustCreate(t, h, mockUtil, deletedStuck, old)
	mockUtil.EXPECT().TimeNow().Return(timePtr(old))
	if err := h.InterpretDelete(ctx, deletedStuck.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.InterpretReapCandidates(ctx, recent.Add(-time.Minute), recent.Add(-time.Minute), recent)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	has := func(list []*interpret.Interpret, id uuid.UUID) bool {
		for _, i := range list {
			if i.ID == id {
				return true
			}
		}
		return false
	}

	for _, id := range []uuid.UUID{stuckEnding.ID, stuckStarting.ID, deletedStuck.ID} {
		if !has(res.Stuck, id) {
			t.Errorf("Wrong match. %s must be stuck", id)
		}
	}
	for _, id := range []uuid.UUID{freshEnding.ID, rotateDue.ID, endedOld.ID, initOld.ID} {
		if has(res.Stuck, id) {
			t.Errorf("Wrong match. %s must not be stuck", id)
		}
	}
	if !has(res.RotateDue, rotateDue.ID) || has(res.RotateDue, rotateLater.ID) || has(res.RotateDue, stuckEnding.ID) {
		t.Errorf("Wrong match. rotate due: %v", res.RotateDue)
	}
	if !has(res.Initiating, initOld.ID) || has(res.Initiating, initFresh.ID) || has(res.Initiating, stuckStarting.ID) {
		t.Errorf("Wrong match. initiating: %v", res.Initiating)
	}
	if res.IsEmpty() {
		t.Errorf("Wrong match. the scan found rows")
	}

	// claim: the first replica wins, the second finds the heartbeat fresh
	claimTime := time.Date(2020, time.January, 1, 2, 0, 0, 0, time.UTC)
	limit := claimTime.Add(-time.Minute)
	mockUtil.EXPECT().TimeNow().Return(timePtr(claimTime)).Times(2)

	won, err := h.InterpretClaimStuck(ctx, stuckEnding.ID, limit)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	won, err = h.InterpretClaimStuck(ctx, stuckEnding.ID, limit)
	if err != nil || won {
		t.Errorf("Wrong match. the second claim must lose. got: %v, err: %v", won, err)
	}

	// not a starting or ending session
	mockUtil.EXPECT().TimeNow().Return(timePtr(claimTime))
	won, err = h.InterpretClaimStuck(ctx, rotateDue.ID, limit)
	if err != nil || won {
		t.Errorf("Wrong match. a progressing session is not claimed as stuck. got: %v, err: %v", won, err)
	}
}

func Test_InterpretUsageAdd(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	data := testInterpret("000000000900", seedCustomer("000000000900"), interpret.StatusProgressing)
	mustCreate(t, h, mockUtil, data, time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC))

	// the fixture starts at 3, 40, 50, 60
	if err := h.InterpretUsageAdd(ctx, data.ID, 1, 10, 12, 12); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if err := h.InterpretUsageAdd(ctx, data.ID, 1, 5, 6, 7); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	res, err := h.InterpretGet(ctx, data.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.UtteranceCount != 5 || res.TranslateInChars != 55 || res.TranslateOutChars != 68 || res.TTSChars != 79 {
		t.Errorf("Wrong match. got: %d, %d, %d, %d", res.UtteranceCount, res.TranslateInChars, res.TranslateOutChars, res.TTSChars)
	}
}

// equalInterpret compares two interprets, the times by instant.
func equalInterpret(a, b *interpret.Interpret) bool {
	eq := func(x, y *time.Time) bool {
		if x == nil || y == nil {
			return x == y
		}
		return x.Equal(*y)
	}

	ac, bc := *a, *b
	if !eq(a.TMRotate, b.TMRotate) || !eq(a.TMStart, b.TMStart) || !eq(a.TMEnd, b.TMEnd) ||
		!eq(a.TMCreate, b.TMCreate) || !eq(a.TMUpdate, b.TMUpdate) || !eq(a.TMDelete, b.TMDelete) {
		return false
	}
	ac.TMRotate, ac.TMStart, ac.TMEnd, ac.TMCreate, ac.TMUpdate, ac.TMDelete = nil, nil, nil, nil, nil, nil
	bc.TMRotate, bc.TMStart, bc.TMEnd, bc.TMCreate, bc.TMUpdate, bc.TMDelete = nil, nil, nil, nil, nil, nil

	return ac == bc
}
