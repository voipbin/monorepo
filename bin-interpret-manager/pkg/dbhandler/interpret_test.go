package dbhandler

import (
	"context"
	"fmt"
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
		ActiveflowID:          id("0002"),
		ConfbridgeID:          id("0003"),
		CallID:                id("0004"),
		PeerCallID:            id("0005"),
		Language:              "en-US",
		PeerLanguage:          "es-ES",
		KeepOriginalAudio:     true,
		OriginalAttenuationDB: 12,
		Provider:              "elevenlabs",
		PeerVoiceID:           "voice-peer",
		VoiceID:               "voice-self",
		Direction:             interpret.DirectionOut,
		Status:                status,
		EndReason:             interpret.EndReasonNone,
		ErrorMessage:          "",
		TranscribeID:          id("0006"),
		SpeakingID:            id("0008"),
		SpeakingPodID:         "pod-a",
		TranscribeGeneration:  2,
		TMRotate:              timePtr(time.Date(2023, time.February, 15, 4, 0, 0, 0, time.UTC)),
		PrevTranscribeID:      id("0010"),

		InTranscribeID:         id("0011"),
		InPrevTranscribeID:     id("0012"),
		InSpeakingID:           id("0013"),
		InSpeakingPodID:        "pod-in",
		InTranscribeGeneration: 4,
		InTMRotate:             timePtr(time.Date(2023, time.February, 15, 4, 30, 0, 0, time.UTC)),

		UtteranceCount:    3,
		TranslateInChars:  40,
		TranslateOutChars: 50,
		TTSChars:          60,
		TMStart:           timePtr(time.Date(2023, time.February, 15, 3, 30, 0, 0, time.UTC)),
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
		{"call filter", 10, "", map[interpret.Field]any{interpret.FieldCallID: a.CallID}, []uuid.UUID{a.ID}},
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
		interpret.FieldSpeakingID:        newSpeaking,
		interpret.FieldSpeakingPodID:     "pod-z",
		interpret.FieldErrorMessage:      "volume failed",
		interpret.FieldKeepOriginalAudio: false,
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
	if res.SpeakingID != newSpeaking || res.SpeakingPodID != "pod-z" || res.ErrorMessage != "volume failed" || res.KeepOriginalAudio {
		t.Errorf("Wrong match. got: %+v", res)
	}
	if res.TMUpdate == nil || !res.TMUpdate.Equal(updateTime) {
		t.Errorf("Wrong match. expect tm_update: %v, got: %v", updateTime, res.TMUpdate)
	}
	// untouched fields stay
	if res.TranscribeID != data.TranscribeID || res.Status != interpret.StatusStarting {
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

	// an empty result is 0, not NULL
	res, err = h.InterpretCountActiveByCustomer(ctx, seedCustomer("0000000004ff"))
	if err != nil || res != 0 {
		t.Errorf("Wrong match. expect: 0, got: %d, err: %v", res, err)
	}
}

// Test_InterpretCountActiveByCustomer_weight pins the weight: a both session uses two slots, in, out and the
// session of the previous image (empty direction) use one, a finished or deleted one none.
func Test_InterpretCountActiveByCustomer_weight(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	now := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		directions []interpret.Direction
		status     interpret.Status
		expect     int
	}{
		{"both uses two", []interpret.Direction{interpret.DirectionBoth}, interpret.StatusProgressing, 2},
		{"in uses one", []interpret.Direction{interpret.DirectionIn}, interpret.StatusInitiating, 1},
		{"out uses one", []interpret.Direction{interpret.DirectionOut}, interpret.StatusStarting, 1},
		{"a row of the previous image uses one", []interpret.Direction{""}, interpret.StatusEnding, 1},
		{"mixed", []interpret.Direction{interpret.DirectionBoth, interpret.DirectionBoth, interpret.DirectionIn, interpret.DirectionOut, ""}, interpret.StatusProgressing, 7},
		{"an ended both row uses none", []interpret.Direction{interpret.DirectionBoth}, interpret.StatusEnded, 0},
		{"a failed both row uses none", []interpret.Direction{interpret.DirectionBoth}, interpret.StatusFailed, 0},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			customerID := seedCustomer(fmt.Sprintf("0000000043%02d", i))
			for j, d := range tt.directions {
				data := testInterpret(fmt.Sprintf("0000000044%02d", i*10+j), customerID, tt.status)
				data.Direction = d
				mustCreate(t, h, mockUtil, data, now)
			}

			res, err := h.InterpretCountActiveByCustomer(ctx, customerID)
			if err != nil || res != tt.expect {
				t.Errorf("Wrong match. expect: %d, got: %d, err: %v", tt.expect, res, err)
			}
		})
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
			fields:    map[interpret.Field]any{interpret.FieldSpeakingPodID: "pod-new"},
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
				if v, ok := tt.fields[interpret.FieldSpeakingPodID]; ok && res.SpeakingPodID != v {
					t.Errorf("Wrong match. expect pod: %v, got: %s", v, res.SpeakingPodID)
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
	won, err := h.InterpretRotateLease(ctx, due.ID, interpret.FlowOut, now, lease)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	won, err = h.InterpretRotateLease(ctx, due.ID, interpret.FlowOut, now, lease.Add(15*time.Second))
	if err != nil || won {
		t.Errorf("Wrong match. the second claim must lose. got: %v, err: %v", won, err)
	}
	res, err := h.InterpretGet(ctx, due.ID)
	if err != nil || res.TMRotate == nil || !res.TMRotate.Equal(lease) {
		t.Errorf("Wrong match. expect tm_rotate: %v, got: %+v, err: %v", lease, res, err)
	}

	// the lease expires: a later claim wins again
	won, err = h.InterpretRotateLease(ctx, due.ID, interpret.FlowOut, lease.Add(time.Second), lease.Add(20*time.Second))
	if err != nil || !won {
		t.Errorf("Wrong match. an expired lease must be claimable. got: %v, err: %v", won, err)
	}

	for name, id := range map[string]uuid.UUID{"not due": notDue.ID, "not progressing": ending.ID, "no rotation time": noRotate.ID} {
		won, err := h.InterpretRotateLease(ctx, id, interpret.FlowOut, now, lease)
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

		expectWon bool
	}{
		{"commit", "000000000700", interpret.StatusProgressing, 2, true},
		{"another rotation won the generation", "000000000702", interpret.StatusProgressing, 1, false},
		{"the session started ending", "000000000703", interpret.StatusEnding, 2, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := testInterpret(tt.seed, seedCustomer(tt.seed), tt.status) // generation 2
			mustCreate(t, h, mockUtil, data, created)

			won, err := h.InterpretRotateCommit(ctx, data.ID, interpret.FlowOut, tt.generation, newID, data.TranscribeID, next)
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

			if !tt.expectWon {
				if res.TranscribeGeneration != 2 || res.TranscribeID != data.TranscribeID || res.PrevTranscribeID != data.PrevTranscribeID {
					t.Errorf("Wrong match. a lost commit must not change the row. got: %+v", res)
				}
				return
			}

			if res.TranscribeGeneration != 3 || res.TMRotate == nil || !res.TMRotate.Equal(next) {
				t.Errorf("Wrong match. got generation: %d, tm_rotate: %v", res.TranscribeGeneration, res.TMRotate)
			}
			if res.TranscribeID != newID || res.PrevTranscribeID != data.TranscribeID {
				t.Errorf("Wrong match. got: %+v", res)
			}
		})
	}
}

// newUnboundRow returns a peer row of a connect that is waiting to be bound.
func newUnboundRow(seed string, customerID uuid.UUID, peerCallID uuid.UUID) *interpret.Interpret {
	data := testInterpret(seed, customerID, interpret.StatusInitiating)
	data.CallID = uuid.Nil
	data.PeerCallID = peerCallID

	return data
}

// mustInsertLegacyPairRow inserts a row in the shape of the old pair model: call_id NULL,
// origin_call_id and peer_call_id filled, language NULL, initiating.
func mustInsertLegacyPairRow(t *testing.T, seed string, customerID uuid.UUID, peerCallID uuid.UUID, created time.Time) uuid.UUID {
	t.Helper()

	id := uuid.FromStringOrNil("b0000000-0000-4000-8000-" + seed[4:] + "0001")
	origin := uuid.FromStringOrNil("b0000000-0000-4000-8000-" + seed[4:] + "0002")
	_, err := dbTest.Exec(
		"INSERT INTO interpret_interprets (id, customer_id, origin_call_id, peer_call_id, origin_language, peer_language, status, tm_create, tm_update) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		id.Bytes(), customerID.Bytes(), origin.Bytes(), peerCallID.Bytes(), "en-US", "es-ES", string(interpret.StatusInitiating), created, created,
	)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	return id
}

// mustSoftDelete sets tm_delete of the row.
func mustSoftDelete(t *testing.T, id uuid.UUID, at time.Time) {
	t.Helper()

	if _, err := dbTest.Exec("UPDATE interpret_interprets SET tm_delete = ? WHERE id = ?", at, id.Bytes()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_InterpretCreate_unboundIsNull(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	peerCall := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008a1")
	data := newUnboundRow("000000000810", seedCustomer("000000000810"), peerCall)
	noPeer := newUnboundRow("000000000811", seedCustomer("000000000810"), uuid.Nil)
	mustCreate(t, h, mockUtil, data, time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, noPeer, time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC))

	for _, c := range []struct {
		id     uuid.UUID
		column string
		isNull bool
	}{
		{data.ID, "call_id", true},
		{data.ID, "peer_call_id", false},
		{noPeer.ID, "call_id", true},
		{noPeer.ID, "peer_call_id", true},
	} {
		var n int
		q := "SELECT COUNT(*) FROM interpret_interprets WHERE id = ? AND " + c.column + " IS NULL"
		if err := dbTest.QueryRowContext(ctx, q, c.id.Bytes()).Scan(&n); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if (n == 1) != c.isNull {
			t.Errorf("Wrong match. column: %s, expect null: %v, got count: %d", c.column, c.isNull, n)
		}
	}
}

func Test_InterpretListActiveByConfbridge(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000000000820")
	confbridgeID := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008b0")
	otherConfbridgeID := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008b1")

	mk := func(seed string, status interpret.Status, confbridge uuid.UUID, day int) *interpret.Interpret {
		data := testInterpret(seed, customerID, status)
		data.ConfbridgeID = confbridge
		mustCreate(t, h, mockUtil, data, time.Date(2023, time.February, day, 0, 0, 0, 0, time.UTC))

		return data
	}

	initiating := mk("000000000821", interpret.StatusInitiating, confbridgeID, 11)
	progressing := mk("000000000822", interpret.StatusProgressing, confbridgeID, 10)
	ending := mk("000000000823", interpret.StatusEnding, confbridgeID, 12)
	_ = mk("000000000824", interpret.StatusEnded, confbridgeID, 13)
	_ = mk("000000000825", interpret.StatusFailed, confbridgeID, 13)
	_ = mk("000000000826", interpret.StatusProgressing, otherConfbridgeID, 13)

	res, err := h.InterpretListActiveByConfbridge(ctx, confbridgeID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	expect := []uuid.UUID{progressing.ID, initiating.ID, ending.ID} // oldest first
	if len(res) != len(expect) {
		t.Fatalf("Wrong match. expect: %v, got: %d rows", expect, len(res))
	}
	for i := range expect {
		if res[i].ID != expect[i] {
			t.Errorf("Wrong match. index: %d, expect: %s, got: %s", i, expect[i], res[i].ID)
		}
	}

	res, err = h.InterpretListActiveByConfbridge(ctx, uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008b9"))
	if err != nil || len(res) != 0 {
		t.Errorf("Wrong match. expect: empty, got: %d rows, err: %v", len(res), err)
	}
}

func Test_InterpretListUnbound(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000000000830")
	peerCall := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008c1")
	otherPeerCall := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008c2")

	// the rows that match
	older := newUnboundRow("000000000831", customerID, peerCall)
	newer := newUnboundRow("000000000832", customerID, peerCall)
	other := newUnboundRow("000000000833", customerID, otherPeerCall)
	mustCreate(t, h, mockUtil, older, time.Date(2023, time.February, 10, 0, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, newer, time.Date(2023, time.February, 11, 0, 0, 0, 0, time.UTC))
	mustCreate(t, h, mockUtil, other, time.Date(2023, time.February, 12, 0, 0, 0, 0, time.UTC))

	// the rows that must not match
	bound := newUnboundRow("000000000834", customerID, peerCall)
	bound.CallID = uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008d1")
	starting := newUnboundRow("000000000835", customerID, peerCall)
	starting.Status = interpret.StatusStarting
	ended := newUnboundRow("000000000836", customerID, peerCall)
	ended.Status = interpret.StatusEnded
	// a row of the old pair model: no call_id, and no peer call
	legacy := newUnboundRow("000000000837", customerID, uuid.Nil)
	// a soft deleted unbound row
	deleted := newUnboundRow("000000000838", customerID, peerCall)
	for _, r := range []*interpret.Interpret{bound, starting, ended, legacy, deleted} {
		mustCreate(t, h, mockUtil, r, time.Date(2023, time.February, 13, 0, 0, 0, 0, time.UTC))
	}
	mustSoftDelete(t, deleted.ID, time.Date(2023, time.February, 13, 1, 0, 0, 0, time.UTC))
	// a row of the old pair model with its real shape: origin_call_id and peer_call_id filled,
	// call_id and language NULL, initiating
	legacyPairID := mustInsertLegacyPairRow(t, "000000000839", customerID, peerCall, time.Date(2023, time.February, 13, 0, 0, 0, 0, time.UTC))

	ids := func(rows []*interpret.Interpret) []uuid.UUID {
		res := []uuid.UUID{}
		for _, r := range rows {
			res = append(res, r.ID)
		}
		return res
	}

	t.Run("by peer call", func(t *testing.T) {
		res, err := h.InterpretListUnboundByPeerCall(ctx, peerCall)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		got := ids(res)
		if len(got) != 2 || got[0] != older.ID || got[1] != newer.ID {
			t.Errorf("Wrong match. expect: [%s %s], got: %v", older.ID, newer.ID, got)
		}
	})

	t.Run("by peer call, neither the old pair row nor the deleted row", func(t *testing.T) {
		res, err := h.InterpretListUnboundByPeerCall(ctx, peerCall)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		for _, r := range res {
			if r.ID == legacyPairID || r.ID == deleted.ID {
				t.Errorf("Wrong match. %s must not be listed", r.ID)
			}
		}
	})

	t.Run("by peer call, another call", func(t *testing.T) {
		res, err := h.InterpretListUnboundByPeerCall(ctx, otherPeerCall)
		if err != nil || len(res) != 1 || res[0].ID != other.ID {
			t.Errorf("Wrong match. expect: [%s], got: %v, err: %v", other.ID, ids(res), err)
		}
	})

	t.Run("by peer call, the nil call matches nothing", func(t *testing.T) {
		res, err := h.InterpretListUnboundByPeerCall(ctx, uuid.Nil)
		if err != nil || len(res) != 0 {
			t.Errorf("Wrong match. expect: empty, got: %v, err: %v", ids(res), err)
		}
	})

	t.Run("all unbound, oldest first and limited", func(t *testing.T) {
		res, err := h.InterpretListUnbound(ctx, 1000)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		// the shared test database holds the rows of the other tests, so only the order of ours is pinned
		pos := map[uuid.UUID]int{}
		for i, r := range res {
			pos[r.ID] = i
			if r.CallID != uuid.Nil || r.Status != interpret.StatusInitiating || r.PeerCallID == uuid.Nil {
				t.Errorf("Wrong match. not an unbound row: %+v", r)
			}
		}
		for _, id := range []uuid.UUID{older.ID, newer.ID, other.ID} {
			if _, ok := pos[id]; !ok {
				t.Fatalf("Wrong match. %s must be listed", id)
			}
		}
		if pos[older.ID] >= pos[newer.ID] || pos[newer.ID] >= pos[other.ID] {
			t.Errorf("Wrong match. oldest first expected, got positions: %v", pos)
		}
		for _, id := range []uuid.UUID{bound.ID, starting.ID, ended.ID, legacy.ID, deleted.ID, legacyPairID} {
			if _, ok := pos[id]; ok {
				t.Errorf("Wrong match. %s must not be listed", id)
			}
		}

		res, err = h.InterpretListUnbound(ctx, 1)
		if err != nil || len(res) != 1 {
			t.Errorf("Wrong match. expect: 1 row, got: %d, err: %v", len(res), err)
		}
	})
}

func Test_InterpretBindCall(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	bindTime := time.Date(2023, time.February, 15, 3, 1, 0, 0, time.UTC)
	callA := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008e1")
	callB := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008e2")
	peerCall := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000008e3")

	tests := []struct {
		name string
		seed string

		status     interpret.Status
		boundCall  uuid.UUID
		expectWon  bool
		expectCall uuid.UUID
	}{
		{"unbound initiating row", "000000000840", interpret.StatusInitiating, uuid.Nil, true, callA},
		{"already bound by another event", "000000000841", interpret.StatusInitiating, callB, false, callB},
		{"the row ended meanwhile", "000000000842", interpret.StatusEnding, uuid.Nil, false, uuid.Nil},
		{"the row is progressing", "000000000843", interpret.StatusProgressing, uuid.Nil, false, uuid.Nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := newUnboundRow(tt.seed, seedCustomer(tt.seed), peerCall)
			data.Status = tt.status
			data.CallID = tt.boundCall
			mustCreate(t, h, mockUtil, data, created)

			mockUtil.EXPECT().TimeNow().Return(timePtr(bindTime))
			won, err := h.InterpretBindCall(ctx, data.ID, callA)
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
			if res.CallID != tt.expectCall {
				t.Errorf("Wrong match. expect call: %s, got: %s", tt.expectCall, res.CallID)
			}
			if res.PeerCallID != peerCall {
				t.Errorf("Wrong match. the peer call must not be recomputed. got: %s", res.PeerCallID)
			}
			if tt.expectWon && (res.TMUpdate == nil || !res.TMUpdate.Equal(bindTime)) {
				t.Errorf("Wrong match. expect tm_update: %v, got: %v", bindTime, res.TMUpdate)
			}
			if !tt.expectWon && !res.TMUpdate.Equal(created) {
				t.Errorf("Wrong match. a lost bind must not touch the row. got tm_update: %v", res.TMUpdate)
			}
		})
	}

	t.Run("a soft deleted initiating row is not bound", func(t *testing.T) {
		data := newUnboundRow("000000000845", seedCustomer("000000000845"), peerCall)
		mustCreate(t, h, mockUtil, data, created)
		mustSoftDelete(t, data.ID, created.Add(time.Second))

		mockUtil.EXPECT().TimeNow().Return(timePtr(bindTime))
		won, err := h.InterpretBindCall(ctx, data.ID, callA)
		if err != nil || won {
			t.Errorf("Wrong match. expect: false, got: %v, err: %v", won, err)
		}

		res, err := h.InterpretGet(ctx, data.ID)
		if err != nil || res.CallID != uuid.Nil {
			t.Errorf("Wrong match. the deleted row must stay unbound. got: %+v, err: %v", res, err)
		}
	})

	t.Run("two binds race, one wins", func(t *testing.T) {
		data := newUnboundRow("000000000844", seedCustomer("000000000844"), peerCall)
		mustCreate(t, h, mockUtil, data, created)

		mockUtil.EXPECT().TimeNow().Return(timePtr(bindTime)).Times(2)
		first, err1 := h.InterpretBindCall(ctx, data.ID, callA)
		second, err2 := h.InterpretBindCall(ctx, data.ID, callB)
		if err1 != nil || err2 != nil || !first || second {
			t.Errorf("Wrong match. expect: true, false, got: %v, %v, err: %v %v", first, second, err1, err2)
		}

		res, err := h.InterpretGet(ctx, data.ID)
		if err != nil || res.CallID != callA {
			t.Errorf("Wrong match. expect call: %s, got: %+v, err: %v", callA, res, err)
		}
	})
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
	if !eq(a.TMRotate, b.TMRotate) || !eq(a.InTMRotate, b.InTMRotate) || !eq(a.TMStart, b.TMStart) || !eq(a.TMEnd, b.TMEnd) ||
		!eq(a.TMCreate, b.TMCreate) || !eq(a.TMUpdate, b.TMUpdate) || !eq(a.TMDelete, b.TMDelete) {
		return false
	}
	ac.TMRotate, ac.InTMRotate, ac.TMStart, ac.TMEnd, ac.TMCreate, ac.TMUpdate, ac.TMDelete = nil, nil, nil, nil, nil, nil, nil
	bc.TMRotate, bc.InTMRotate, bc.TMStart, bc.TMEnd, bc.TMCreate, bc.TMUpdate, bc.TMDelete = nil, nil, nil, nil, nil, nil, nil

	return ac == bc
}

// Test_InterpretRotate_inFlow pins that the lease and the commit of the in flow use the in_ columns and leave the
// columns of the out flow alone.
func Test_InterpretRotate_inFlow(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	now := time.Date(2023, time.February, 15, 5, 0, 0, 0, time.UTC)
	lease := now.Add(15 * time.Second)
	next := now.Add(240 * time.Second)

	data := testInterpret("000000000610", seedCustomer("000000000610"), interpret.StatusProgressing)
	data.Direction = interpret.DirectionBoth
	data.TMRotate = timePtr(now.Add(time.Hour)) // the out flow is not due
	data.InTMRotate = timePtr(now.Add(-time.Second))
	mustCreate(t, h, mockUtil, data, created)

	// the out flow is not due, the in flow is
	won, err := h.InterpretRotateLease(ctx, data.ID, interpret.FlowOut, now, lease)
	if err != nil || won {
		t.Errorf("Wrong match. the out flow is not due. got: %v, err: %v", won, err)
	}
	won, err = h.InterpretRotateLease(ctx, data.ID, interpret.FlowIn, now, lease)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	won, err = h.InterpretRotateLease(ctx, data.ID, interpret.FlowIn, now, lease)
	if err != nil || won {
		t.Errorf("Wrong match. the second claim must lose. got: %v, err: %v", won, err)
	}

	res, err := h.InterpretGet(ctx, data.ID)
	if err != nil || res.InTMRotate == nil || !res.InTMRotate.Equal(lease) || !res.TMRotate.Equal(*data.TMRotate) {
		t.Fatalf("Wrong match. expect in_tm_rotate: %v, got: %+v, err: %v", lease, res, err)
	}

	newID := uuid.FromStringOrNil("b0000000-0000-4000-8000-0000000007bb")

	// the generation of the in flow is compared (4), the one of the out flow (2) is not
	won, err = h.InterpretRotateCommit(ctx, data.ID, interpret.FlowIn, 2, newID, data.InTranscribeID, next)
	if err != nil || won {
		t.Errorf("Wrong match. the generation of the out flow must not match. got: %v, err: %v", won, err)
	}
	won, err = h.InterpretRotateCommit(ctx, data.ID, interpret.FlowIn, 4, newID, data.InTranscribeID, next)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}

	res, err = h.InterpretGet(ctx, data.ID)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.InTranscribeGeneration != 5 || res.InTranscribeID != newID || res.InPrevTranscribeID != data.InTranscribeID || res.InTMRotate == nil || !res.InTMRotate.Equal(next) {
		t.Errorf("Wrong match. the in flow was not committed. got: %+v", res)
	}
	if res.TranscribeGeneration != 2 || res.TranscribeID != data.TranscribeID || res.PrevTranscribeID != data.PrevTranscribeID {
		t.Errorf("Wrong match. the out flow must not change. got: %+v", res)
	}
}

// Test_InterpretReapCandidates_rotateDue pins that a session is rotate due when either of the two columns is
// due, and that a NULL column is never due and does not hide the other one (the order is by LEAST of COALESCE).
func Test_InterpretReapCandidates_rotateDue(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	old := time.Date(2021, time.January, 1, 0, 0, 0, 0, time.UTC)
	due := old.Add(time.Hour)
	past := old.Add(-time.Hour)
	future := old.Add(24 * time.Hour)

	mk := func(seed string, direction interpret.Direction, status interpret.Status, out *time.Time, in *time.Time) *interpret.Interpret {
		d := testInterpret(seed, seedCustomer(seed), status)
		d.Direction = direction
		d.TMRotate = out
		d.InTMRotate = in
		mustCreate(t, h, mockUtil, d, old)

		return d
	}

	outOnly := mk("000000000a01", interpret.DirectionOut, interpret.StatusProgressing, timePtr(past), nil)
	inOnly := mk("000000000a02", interpret.DirectionIn, interpret.StatusProgressing, nil, timePtr(past.Add(-time.Hour)))
	bothInDue := mk("000000000a03", interpret.DirectionBoth, interpret.StatusProgressing, timePtr(future), timePtr(past.Add(-2*time.Hour)))
	bothOutDue := mk("000000000a04", interpret.DirectionBoth, interpret.StatusProgressing, timePtr(past.Add(-3*time.Hour)), timePtr(future))
	bothNone := mk("000000000a05", interpret.DirectionBoth, interpret.StatusProgressing, timePtr(future), timePtr(future))
	neither := mk("000000000a06", interpret.DirectionIn, interpret.StatusProgressing, nil, nil)
	notProgressing := mk("000000000a07", interpret.DirectionBoth, interpret.StatusEnding, timePtr(past), timePtr(past))

	res, err := h.InterpretReapCandidates(ctx, old, due, old)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	index := map[uuid.UUID]int{}
	for i, r := range res.RotateDue {
		index[r.ID] = i
	}

	for name, id := range map[string]uuid.UUID{"out only": outOnly.ID, "in only": inOnly.ID, "both, in due": bothInDue.ID, "both, out due": bothOutDue.ID} {
		if _, ok := index[id]; !ok {
			t.Errorf("Wrong match. %s must be rotate due", name)
		}
	}
	for name, id := range map[string]uuid.UUID{"both, none due": bothNone.ID, "no column": neither.ID, "not progressing": notProgressing.ID} {
		if _, ok := index[id]; ok {
			t.Errorf("Wrong match. %s must not be rotate due", name)
		}
	}

	// the earlier of the two columns decides the order: both with out due earliest, then both with in due, then in only, then out only
	if index[bothOutDue.ID] >= index[bothInDue.ID] || index[bothInDue.ID] >= index[inOnly.ID] || index[inOnly.ID] >= index[outOnly.ID] {
		t.Errorf("Wrong match. the order is by the earlier due column. got: %v", index)
	}
}
