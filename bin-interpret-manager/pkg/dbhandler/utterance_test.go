package dbhandler

import (
	"context"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
)

func testUtterance(n string, customerID uuid.UUID, interpretID uuid.UUID) *utterance.Utterance {
	return &utterance.Utterance{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("d0000000-0000-4000-8000-" + n),
			CustomerID: customerID,
		},
		InterpretID:      interpretID,
		SpeakerCallID:    uuid.FromStringOrNil("d1000000-0000-4000-8000-" + n),
		ListenerCallID:   uuid.FromStringOrNil("d2000000-0000-4000-8000-" + n),
		SpeakerLanguage:  "en-US",
		ListenerLanguage: "es-ES",
		SpeechText:       "synthetic speech " + n,
		TranslatedText:   "synthetic translation " + n,
		TMSpeechStart:    timePtr(time.Date(2023, time.February, 15, 3, 22, 10, 0, time.UTC)),
		TMSpeechEnd:      timePtr(time.Date(2023, time.February, 15, 3, 22, 12, 0, time.UTC)),
		TMPlayStartEst:   timePtr(time.Date(2023, time.February, 15, 3, 22, 15, 0, time.UTC)),
		LatencyMS:        2400,
	}
}

func Test_UtteranceCreateList(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000001000000")
	interpretID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000001000")
	otherInterpretID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000001001")

	first := testUtterance("000000001001", customerID, interpretID)
	second := testUtterance("000000001002", customerID, interpretID)
	other := testUtterance("000000001003", customerID, otherInterpretID)

	for i, u := range []*utterance.Utterance{first, second, other} {
		now := time.Date(2023, time.February, 15+i, 3, 22, 17, 0, time.UTC)
		mockUtil.EXPECT().TimeNow().Return(timePtr(now))
		if err := h.UtteranceCreate(ctx, u); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.NewUtilHandler().TimeGetCurTime()).AnyTimes()

	res, err := h.UtteranceList(ctx, 10, "", map[utterance.Field]any{
		utterance.FieldInterpretID: interpretID,
		utterance.FieldCustomerID:  customerID,
		utterance.FieldDeleted:     false,
	})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(res) != 2 || res[0].ID != second.ID || res[1].ID != first.ID {
		t.Fatalf("Wrong match. expect: [second, first], got: %+v", res)
	}

	// every stored field comes back
	got := res[1]
	if got.InterpretID != interpretID || got.SpeakerCallID != first.SpeakerCallID || got.ListenerCallID != first.ListenerCallID ||
		got.SpeakerLanguage != "en-US" || got.ListenerLanguage != "es-ES" ||
		got.SpeechText != first.SpeechText || got.TranslatedText != first.TranslatedText ||
		got.LatencyMS != 2400 || got.TMDelete != nil {
		t.Errorf("Wrong match. got: %+v", got)
	}
	if got.TMSpeechStart == nil || !got.TMSpeechStart.Equal(*first.TMSpeechStart) ||
		got.TMSpeechEnd == nil || !got.TMSpeechEnd.Equal(*first.TMSpeechEnd) ||
		got.TMPlayStartEst == nil || !got.TMPlayStartEst.Equal(*first.TMPlayStartEst) ||
		got.TMCreate == nil || !got.TMCreate.Equal(time.Date(2023, time.February, 15, 3, 22, 17, 0, time.UTC)) {
		t.Errorf("Wrong match. times: %+v", got)
	}

	// page: the token is the tm_create of the last row of the previous page
	res, err = h.UtteranceList(ctx, 10, "2023-02-16", map[utterance.Field]any{utterance.FieldInterpretID: interpretID})
	if err != nil || len(res) != 1 || res[0].ID != first.ID {
		t.Errorf("Wrong match. expect: [first], got: %+v, err: %v", res, err)
	}
}

func Test_UtteranceNullTimes(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	interpretID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000001010")
	u := testUtterance("000000001011", seedCustomer("000001000010"), interpretID)
	u.TMSpeechStart, u.TMSpeechEnd, u.TMPlayStartEst = nil, nil, nil

	mockUtil.EXPECT().TimeNow().Return(timePtr(time.Date(2023, time.February, 15, 3, 22, 17, 0, time.UTC)))
	if err := h.UtteranceCreate(ctx, u); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.NewUtilHandler().TimeGetCurTime())
	res, err := h.UtteranceList(ctx, 10, "", map[utterance.Field]any{utterance.FieldInterpretID: interpretID})
	if err != nil || len(res) != 1 {
		t.Fatalf("Wrong match. got: %+v, err: %v", res, err)
	}
	if res[0].TMSpeechStart != nil || res[0].TMSpeechEnd != nil || res[0].TMPlayStartEst != nil {
		t.Errorf("Wrong match. unknown times must stay nil. got: %+v", res[0])
	}
}

func Test_InterpretDelete_cascade(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000002000000")
	target := testInterpret("000002000001", customerID, interpret.StatusEnded)
	bystander := testInterpret("000002000002", customerID, interpret.StatusEnded)
	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)
	mustCreate(t, h, mockUtil, target, created)
	mustCreate(t, h, mockUtil, bystander, created)

	for i, u := range []*utterance.Utterance{
		testUtterance("000000002001", customerID, target.ID),
		testUtterance("000000002002", customerID, target.ID),
		testUtterance("000000002003", customerID, bystander.ID),
	} {
		mockUtil.EXPECT().TimeNow().Return(timePtr(created.Add(time.Duration(i) * time.Second)))
		if err := h.UtteranceCreate(ctx, u); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	deleteTime := time.Date(2023, time.February, 15, 5, 0, 0, 0, time.UTC)
	mockUtil.EXPECT().TimeNow().Return(timePtr(deleteTime))
	if err := h.InterpretDelete(ctx, target.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the row stays readable and is marked
	res, err := h.InterpretGet(ctx, target.ID)
	if err != nil || res.TMDelete == nil || !res.TMDelete.Equal(deleteTime) || res.TMUpdate == nil || !res.TMUpdate.Equal(deleteTime) {
		t.Errorf("Wrong match. got: %+v, err: %v", res, err)
	}
	res, err = h.InterpretGet(ctx, bystander.ID)
	if err != nil || res.TMDelete != nil {
		t.Errorf("Wrong match. the other session must stay. got: %+v, err: %v", res, err)
	}

	// the utterances of the deleted session are hidden, the other session keeps its own
	mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.NewUtilHandler().TimeGetCurTime()).AnyTimes()
	list, err := h.UtteranceList(ctx, 10, "", map[utterance.Field]any{utterance.FieldInterpretID: target.ID, utterance.FieldDeleted: false})
	if err != nil || len(list) != 0 {
		t.Errorf("Wrong match. expect: none, got: %+v, err: %v", list, err)
	}
	list, err = h.UtteranceList(ctx, 10, "", map[utterance.Field]any{utterance.FieldInterpretID: target.ID})
	if err != nil || len(list) != 2 || list[0].TMDelete == nil {
		t.Errorf("Wrong match. the rows stay and are marked. got: %+v, err: %v", list, err)
	}
	list, err = h.UtteranceList(ctx, 10, "", map[utterance.Field]any{utterance.FieldInterpretID: bystander.ID, utterance.FieldDeleted: false})
	if err != nil || len(list) != 1 {
		t.Errorf("Wrong match. expect: 1, got: %+v, err: %v", list, err)
	}
}

func Test_UtteranceDeleteByInterpret(t *testing.T) {
	h, mockUtil := newTestHandler(t)
	ctx := context.Background()

	customerID := seedCustomer("000003000000")
	interpretID := uuid.FromStringOrNil("b0000000-0000-4000-8000-000000003001")
	created := time.Date(2023, time.February, 15, 3, 0, 0, 0, time.UTC)

	mockUtil.EXPECT().TimeNow().Return(timePtr(created))
	if err := h.UtteranceCreate(ctx, testUtterance("000000003002", customerID, interpretID)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	first := created.Add(time.Hour)
	mockUtil.EXPECT().TimeNow().Return(timePtr(first))
	if err := h.UtteranceDeleteByInterpret(ctx, interpretID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// a second delete does not move the delete time
	mockUtil.EXPECT().TimeNow().Return(timePtr(first.Add(time.Hour)))
	if err := h.UtteranceDeleteByInterpret(ctx, interpretID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockUtil.EXPECT().TimeGetCurTime().Return(utilhandler.NewUtilHandler().TimeGetCurTime())
	list, err := h.UtteranceList(ctx, 10, "", map[utterance.Field]any{utterance.FieldInterpretID: interpretID})
	if err != nil || len(list) != 1 || list[0].TMDelete == nil || !list[0].TMDelete.Equal(first) {
		t.Errorf("Wrong match. expect delete time: %v, got: %+v, err: %v", first, list, err)
	}
}
