package accounthandler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
	"monorepo/bin-conversation-manager/pkg/whatsapphandler"
)

const storedWhatsApp = `{"phone_number_id":"111","app_secret":"fake-app-secret"}`

func Test_Update_providerDataMerge(t *testing.T) {
	tests := []struct {
		name string

		storedType account.Type
		stored     string
		fields     map[account.Field]any

		// expectStored is the provider_data after the call
		expectStored string
		expectWrite  bool
		expectErr    bool
	}{
		{
			name:       "omitted app_secret is kept",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)},
			expectStored: `{"app_secret":"fake-app-secret","phone_number_id":"222"}`, expectWrite: true,
		},
		{
			name:       "omitted phone_number_id is kept",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"app_secret":"new-fake"}`)},
			expectStored: `{"app_secret":"new-fake","phone_number_id":"111"}`, expectWrite: true,
		},
		{
			name:       "empty object keeps everything",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{}`)},
			expectStored: `{"app_secret":"fake-app-secret","phone_number_id":"111"}`, expectWrite: true,
		},
		{
			name:       "null key value keeps the stored value",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"app_secret":null}`)},
			expectStored: `{"app_secret":"fake-app-secret","phone_number_id":"111"}`, expectWrite: true,
		},
		{
			name:       "empty string removes app_secret",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"app_secret":""}`)},
			expectStored: `{"phone_number_id":"111"}`, expectWrite: true,
		},
		{
			name:       "stored null",
			storedType: account.TypeWhatsApp, stored: `null`,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)},
			expectStored: `{"phone_number_id":"222"}`, expectWrite: true,
		},
		{
			name:       "stored value is not an object",
			storedType: account.TypeWhatsApp, stored: `"broken"`,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)},
			expectStored: `{"phone_number_id":"222"}`, expectWrite: true,
		},
		{
			name:       "request null with another field keeps the stored value",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldName: "n", account.FieldProviderData: json.RawMessage(`null`)},
			expectStored: storedWhatsApp, expectWrite: true,
		},
		{
			name:       "type change to whatsapp as string merges",
			storedType: account.TypeSMS, stored: `{"app_secret":"fake-app-secret"}`,
			fields:       map[account.Field]any{account.FieldType: "whatsapp", account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)},
			expectStored: `{"app_secret":"fake-app-secret","phone_number_id":"222"}`, expectWrite: true,
		},
		{
			name:       "type change to whatsapp as Type merges",
			storedType: account.TypeSMS, stored: `{"app_secret":"fake-app-secret"}`,
			fields:       map[account.Field]any{account.FieldType: account.TypeWhatsApp, account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)},
			expectStored: `{"app_secret":"fake-app-secret","phone_number_id":"222"}`, expectWrite: true,
		},
		{
			name:       "empty phone_number_id is rejected without a write",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldName: "n", account.FieldProviderData: json.RawMessage(`{"phone_number_id":""}`)},
			expectStored: storedWhatsApp, expectErr: true,
		},
		{
			name:       "wrong value type is rejected without a write",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":1}`)},
			expectStored: storedWhatsApp, expectErr: true,
		},
		{
			name:       "request value is not an object",
			storedType: account.TypeWhatsApp, stored: storedWhatsApp,
			fields:       map[account.Field]any{account.FieldProviderData: json.RawMessage(`"text"`)},
			expectStored: storedWhatsApp, expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &accountHandler{
				db:              mockDB,
				notifyHandler:   mockNotify,
				whatsappHandler: whatsapphandler.NewWhatsAppHandler(requesthandler.NewMockRequestHandler(mc)),
			}

			ctx := context.Background()
			id := uuid.FromStringOrNil("6d5c2d0a-c1a1-11f0-9d19-27d9e432deb5")
			stored := account.Account{
				Identity:     commonidentity.Identity{ID: id},
				Type:         tt.storedType,
				ProviderData: json.RawMessage(tt.stored),
			}

			// the cache backed AccountGet has no expectation: it must not be used on this path
			mockDB.EXPECT().AccountGetFromDB(ctx, id).DoAndReturn(func(context.Context, uuid.UUID) (*account.Account, error) {
				res := stored
				return &res, nil
			}).MinTimes(1)

			written := false
			if tt.expectWrite {
				mockDB.EXPECT().AccountUpdate(ctx, id, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[account.Field]any) error {
					written = true
					if v, ok := fields[account.FieldProviderData]; ok {
						stored.ProviderData = v.(json.RawMessage)
					}
					if _, ok := fields[account.FieldType]; ok {
						stored.Type = account.TypeWhatsApp
					}
					return nil
				})
				mockNotify.EXPECT().PublishWebhookEvent(ctx, stored.CustomerID, account.EventTypeAccountUpdated, gomock.Any())
			}

			res, err := h.Update(ctx, id, tt.fields)
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong error. expectErr: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr {
				// a rejected provider_data is a 400 with a reason and without values
				var ve *cerrors.VoipbinError
				if !errors.As(err, &ve) || ve.Status != cerrors.StatusInvalidArgument || ve.Reason != "INVALID_PROVIDER_DATA" {
					t.Fatalf("Wrong error. expect: INVALID_PROVIDER_DATA, got: %v", err)
				}
				for _, value := range []string{"fake-app-secret", "text", "111"} {
					if strings.Contains(err.Error(), value) {
						t.Errorf("The error quotes a value: %v", err)
					}
				}
			}
			if written != tt.expectWrite {
				t.Errorf("Wrong write. expect: %v, got: %v", tt.expectWrite, written)
			}
			if string(stored.ProviderData) != tt.expectStored {
				t.Errorf("Wrong stored provider_data. expect: %s, got: %s", tt.expectStored, stored.ProviderData)
			}
			if err == nil && !reflect.DeepEqual(res.ProviderData, stored.ProviderData) {
				t.Errorf("Wrong result. expect: %s, got: %s", stored.ProviderData, res.ProviderData)
			}
		})
	}
}

func Test_Update_providerDataMerge_notFound(t *testing.T) {
	mc := gomock.NewController(t)

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &accountHandler{db: mockDB}

	ctx := context.Background()
	id := uuid.FromStringOrNil("6d5c2d0a-c1a1-11f0-9d19-27d9e432deb5")
	mockDB.EXPECT().AccountGetFromDB(ctx, id).Return(nil, dbhandler.ErrNotFound)

	_, err := h.Update(ctx, id, map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)})
	if !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong error. expect: %v, got: %v", dbhandler.ErrNotFound, err)
	}
	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) {
		t.Errorf("Wrong error. expect the untyped error of today, got: %v", ve)
	}
}

// line accounts keep the replace behaviour and the order "write, then setup".
func Test_Update_providerDataNotMerged(t *testing.T) {
	mc := gomock.NewController(t)

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockLine := linehandler.NewMockLineHandler(mc)
	h := &accountHandler{db: mockDB, notifyHandler: mockNotify, lineHandler: mockLine}

	ctx := context.Background()
	id := uuid.FromStringOrNil("6d5c2d0a-c1a1-11f0-9d19-27d9e432deb5")
	ac := &account.Account{Identity: commonidentity.Identity{ID: id}, Type: account.TypeLine}
	fields := map[account.Field]any{account.FieldProviderData: json.RawMessage(`null`)}
	expectFields := map[account.Field]any{account.FieldProviderData: json.RawMessage(`null`)}

	mockDB.EXPECT().AccountGetFromDB(ctx, id).Return(ac, nil)
	gomock.InOrder(
		mockDB.EXPECT().AccountUpdate(ctx, id, expectFields).Return(nil),
		mockDB.EXPECT().AccountGet(ctx, id).Return(ac, nil),
		mockLine.EXPECT().Setup(ctx, ac).Return(errors.New("setup failed")),
	)

	if _, err := h.Update(ctx, id, fields); err == nil || !strings.Contains(err.Error(), "setup failed") {
		t.Errorf("Wrong error. got: %v", err)
	}
}

func Test_Update_providerDataMerge_signatureStillVerifies(t *testing.T) {
	mc := gomock.NewController(t)

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	wa := whatsapphandler.NewWhatsAppHandler(requesthandler.NewMockRequestHandler(mc))
	h := &accountHandler{db: mockDB, notifyHandler: mockNotify, whatsappHandler: wa}

	ctx := context.Background()
	id := uuid.FromStringOrNil("6d5c2d0a-c1a1-11f0-9d19-27d9e432deb5")
	stored := account.Account{Type: account.TypeWhatsApp, ProviderData: json.RawMessage(storedWhatsApp)}

	mockDB.EXPECT().AccountGetFromDB(ctx, id).DoAndReturn(func(context.Context, uuid.UUID) (*account.Account, error) {
		res := stored
		return &res, nil
	}).Times(2)
	mockDB.EXPECT().AccountUpdate(ctx, id, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[account.Field]any) error {
		stored.ProviderData = fields[account.FieldProviderData].(json.RawMessage)
		return nil
	})
	mockNotify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), account.EventTypeAccountUpdated, gomock.Any())

	res, err := h.Update(ctx, id, map[account.Field]any{account.FieldProviderData: json.RawMessage(`{"phone_number_id":"222"}`)})
	if err != nil {
		t.Fatalf("Wrong error. expect: ok, got: %v", err)
	}

	body := []byte(`{"entry":[]}`)
	mac := hmac.New(sha256.New, []byte("fake-app-secret"))
	mac.Write(body)
	if _, errHook := wa.Hook(ctx, res, body, "sha256="+hex.EncodeToString(mac.Sum(nil))); errHook != nil {
		t.Errorf("Wrong signature verification. expect: ok, got: %v", errHook)
	}
}
