package poppyhandler

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

func Test_Create_signInRefused(t *testing.T) {
	on, off := true, false
	number, bad := "+15550100100", "0100"
	broken := errors.New("database is down")

	tests := []struct {
		name   string
		signIn poppy.SignInChange
		keyErr error

		expectReason string
		expectStatus int
	}{
		{name: "contradiction", signIn: poppy.SignInChange{Enabled: &off, EmailEnabled: &on}, expectReason: "POPPY_SIGN_IN_METHOD_CONFLICT", expectStatus: http.StatusBadRequest},
		{name: "not a number", signIn: poppy.SignInChange{SourceNumber: &bad}, expectReason: "POPPY_SIGN_IN_SOURCE_INVALID", expectStatus: http.StatusBadRequest},
		{name: "phone without a number", signIn: poppy.SignInChange{PhoneEnabled: &on}, expectReason: "POPPY_SIGN_IN_SOURCE_REQUIRED", expectStatus: http.StatusBadRequest},
		{name: "no signing key", signIn: poppy.SignInChange{EmailEnabled: &on}, keyErr: keyhandler.ErrNotUsable, expectReason: "POPPY_SIGN_IN_NOT_CONFIGURED", expectStatus: http.StatusConflict},
		{name: "the key can not be stored", signIn: poppy.SignInChange{PhoneEnabled: &on, SourceNumber: &number}, keyErr: broken},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, _, mockUtil := newTestHandler(mc)
			mockKeys := keyhandler.NewMockKeyHandler(mc)
			h.keys = mockKeys
			if tt.keyErr != nil {
				mockUtil.EXPECT().UUIDCreate().Return(testPoppyID)
				mockKeys.EXPECT().Ensure(gomock.Any(), testPoppyID).Return(tt.keyErr)
			}

			_, err := h.Create(context.Background(), testCustomerID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, tt.signIn)
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, tt.expectStatus)
			} else if !errors.Is(err, broken) {
				t.Errorf("Wrong match. expect: %v, got: %v", broken, err)
			}
		})
	}
}

func Test_Update_signInMethods(t *testing.T) {
	on, off := true, false

	tests := []struct {
		name   string
		stored func(p *poppy.Poppy)
		signIn poppy.SignInChange
		keyErr error

		expectReason string
		expectStatus int
		expectFields map[poppy.Field]any
	}{
		{name: "contradiction", signIn: poppy.SignInChange{Enabled: &off, EmailEnabled: &on}, stored: func(p *poppy.Poppy) { p.SignInEnabled = true }, expectReason: "POPPY_SIGN_IN_METHOD_CONFLICT", expectStatus: http.StatusBadRequest},
		{name: "email on without a signing key", signIn: poppy.SignInChange{EmailEnabled: &on}, keyErr: keyhandler.ErrNotUsable, expectReason: "POPPY_SIGN_IN_NOT_CONFIGURED", expectStatus: http.StatusConflict},
		{name: "master off turns both off", signIn: poppy.SignInChange{Enabled: &off}, stored: func(p *poppy.Poppy) { p.SignInEmailEnabled = true },
			expectFields: map[poppy.Field]any{poppy.FieldSignInEnabled: false, poppy.FieldSignInEmailEnabled: false}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			h, mockDB, _ := newTestHandler(mc)
			mockKeys := keyhandler.NewMockKeyHandler(mc)
			h.keys = mockKeys

			stored := testPoppy()
			if tt.stored != nil {
				tt.stored(stored)
			}
			mockDB.EXPECT().PoppyGetFresh(gomock.Any(), testPoppyID).Return(stored, nil)
			if tt.keyErr != nil {
				mockKeys.EXPECT().Ensure(gomock.Any(), testPoppyID).Return(tt.keyErr)
			}
			if tt.expectFields != nil {
				mockDB.EXPECT().PoppyUpdateIfUnchanged(gomock.Any(), testPoppyID, gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, _ uuid.UUID, _ any, fields map[poppy.Field]any) (bool, error) {
						for k, v := range tt.expectFields {
							if fields[k] != v {
								t.Errorf("Wrong field. key: %s, expect: %v, got: %v", k, v, fields[k])
							}
						}
						return true, nil
					})
				mockDB.EXPECT().PoppyGet(gomock.Any(), testPoppyID).Return(stored, nil)
			}

			_, err := h.Update(context.Background(), testCustomerID, testPoppyID, "Acme", "", "", []string{"example.com"}, uuid.Nil, uuid.Nil, nil, nil, tt.signIn)
			if tt.expectReason != "" {
				assertReason(t, err, tt.expectReason, tt.expectStatus)
			} else if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
