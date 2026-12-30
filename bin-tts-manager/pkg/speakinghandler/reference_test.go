package speakinghandler

import (
	"context"
	"errors"
	"testing"
	"time"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

func Test_sessionEnd(t *testing.T) {
	tmCreate := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	early := tmCreate.Add(time.Hour)
	late := early.Add(time.Hour)
	notFound := cerrors.NotFound("call-manager", "CONFBRIDGE_NOT_FOUND", "The confbridge was not found.")

	tests := []struct {
		name          string
		referenceType streaming.ReferenceType
		confbridge    *cmconfbridge.Confbridge
		err           error

		expect    *time.Time
		expectErr bool
	}{
		{name: "confbridge progressing", referenceType: streaming.ReferenceTypeConfbridge, confbridge: &cmconfbridge.Confbridge{Status: cmconfbridge.StatusProgressing, TMUpdate: &late}},
		{name: "confbridge terminating has no end time", referenceType: streaming.ReferenceTypeConfbridge, confbridge: &cmconfbridge.Confbridge{Status: cmconfbridge.StatusTerminating, TMUpdate: &late}},
		{name: "confbridge terminated", referenceType: streaming.ReferenceTypeConfbridge, confbridge: &cmconfbridge.Confbridge{Status: cmconfbridge.StatusTerminated, TMUpdate: &early}, expect: &early},
		{name: "confbridge terminated and later deleted", referenceType: streaming.ReferenceTypeConfbridge, confbridge: &cmconfbridge.Confbridge{Status: cmconfbridge.StatusTerminated, TMUpdate: &early, TMDelete: &late}, expect: &early},
		{name: "confbridge deleted", referenceType: streaming.ReferenceTypeConfbridge, confbridge: &cmconfbridge.Confbridge{Status: cmconfbridge.StatusProgressing, TMUpdate: &late, TMDelete: &early}, expect: &early},
		{name: "confbridge not found", referenceType: streaming.ReferenceTypeConfbridge, err: notFound, expect: &tmCreate},
		{name: "confbridge unreadable", referenceType: streaming.ReferenceTypeConfbridge, err: errTestDB, expectErr: true},
		{name: "call not found", referenceType: streaming.ReferenceTypeCallJoin, err: requesthandler.ErrNotFound, expect: &tmCreate},
		{name: "call unreadable", referenceType: streaming.ReferenceTypeCallJoin, err: errTestDB, expectErr: true},
		{name: "no reference"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &speakingHandler{requestHandler: mockReq}
			id := uuid.Must(uuid.NewV4())

			switch tt.referenceType {
			case streaming.ReferenceTypeConfbridge:
				mockReq.EXPECT().CallV1ConfbridgeGet(gomock.Any(), id).Return(tt.confbridge, tt.err)
			case streaming.ReferenceTypeCallJoin:
				mockReq.EXPECT().CallV1CallGet(gomock.Any(), id).Return(nil, tt.err)
			}

			res, err := h.sessionEnd(context.Background(), &speaking.Speaking{ReferenceType: tt.referenceType, ReferenceID: id, TMCreate: &tmCreate})
			if tt.expectErr != (err != nil) || (tt.expectErr && !errors.Is(err, tt.err)) {
				t.Errorf("Wrong error. got: %v", err)
			}
			if (tt.expect == nil) != (res == nil) || (res != nil && !res.Equal(*tt.expect)) {
				t.Errorf("Wrong end. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

// A session without a recorded instance has nobody to ask.
func Test_release_noInstance(t *testing.T) {
	h := &speakingHandler{podID: "test-pod"}
	h.release(context.Background(), &speaking.Speaking{})
}

// abandon tries both steps even when they fail.
func Test_abandon_failures(t *testing.T) {
	mc := gomock.NewController(t)
	m := newTestMocks(mc)
	id := uuid.Must(uuid.NewV4())
	m.streaming.EXPECT().Release(gomock.Any(), id).Return(errTestDB)
	m.db.EXPECT().SpeakingUpdateStatus(gomock.Any(), id, []speaking.Status{speaking.StatusInitiating}, speaking.StatusStopped).Return(false, errTestDB)

	m.handler.abandon(context.Background(), id)
}
