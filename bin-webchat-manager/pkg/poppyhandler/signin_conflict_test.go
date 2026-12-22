package poppyhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-webchat-manager/models/poppy"
)

// A settings write that lost against another write reads again and retries, three times at most.
func Test_Update_signInConflict(t *testing.T) {
	tests := []struct {
		name         string
		results      []bool
		expectReason string
	}{
		{name: "written at once", results: []bool{true}},
		{name: "written at the third try", results: []bool{false, false, true}},
		{name: "gives up", results: []bool{false, false, false}, expectReason: "POPPY_UPDATE_CONFLICT"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, mockDB, _ := newTestHandler(mc)
			ctx := context.Background()

			mockDB.EXPECT().PoppyGetFresh(ctx, testPoppyID).Return(testPoppy(), nil).Times(len(tt.results))
			attempt := 0
			mockDB.EXPECT().PoppyUpdateIfUnchanged(ctx, testPoppyID, gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, _ uuid.UUID, _ any, _ map[poppy.Field]any) (bool, error) {
					attempt++
					return tt.results[attempt-1], nil
				}).Times(len(tt.results))
			if tt.expectReason == "" {
				mockDB.EXPECT().PoppyGet(ctx, testPoppyID).Return(testPoppy(), nil)
			}

			limit := 5
			_, err := h.Update(ctx, testCustomerID, testPoppyID, "Acme", "", "", []string{"example.com"}, uuid.Nil, uuid.Nil, nil, nil, poppy.SignInChange{DailySendLimit: &limit})
			if tt.expectReason == "" {
				if err != nil {
					t.Errorf("Wrong error. got: %v", err)
				}
				return
			}
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != tt.expectReason {
				t.Errorf("Wrong error. got: %v", err)
			}
		})
	}
}
