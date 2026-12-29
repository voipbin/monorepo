package callhandler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmverification "monorepo/bin-flow-manager/models/verification"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/dtmf"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// A key of an AI talk passes the verification first. A consumed key is not written to the variables; every other key
// is handled as before. The key is never logged.
func Test_digitsReceived_verification(t *testing.T) {
	confbridgeID := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	outcome := &fmverification.AIResult{Consumed: true, Status: fmverification.AIStatusVerified}

	tests := []struct {
		name          string
		referenceType confbridge.ReferenceType
		confbridgeErr error
		option        map[string]any // replaces the option of the action
		result        *fmverification.AIResult
		digitErr      error
		expectAsk     bool

		expectField *fmverification.AIResult
	}{
		{name: "not an ai talk", referenceType: confbridge.ReferenceTypeConference},
		{name: "consumed", referenceType: confbridge.ReferenceTypeAI, expectAsk: true, result: outcome, expectField: outcome},
		{name: "not consumed", referenceType: confbridge.ReferenceTypeAI, expectAsk: true, result: &fmverification.AIResult{}},
		{name: "verification failure", referenceType: confbridge.ReferenceTypeAI, expectAsk: true, digitErr: errors.New("down"), expectField: &fmverification.AIResult{Consumed: true}},
		{name: "no verification route", referenceType: confbridge.ReferenceTypeAI, expectAsk: true, digitErr: requesthandler.ErrNotFound},
		{name: "broken action option", option: map[string]any{"confbridge_id": 1}, expectField: &fmverification.AIResult{Consumed: true}},
		{name: "confbridge failure", confbridgeErr: errors.New("down"), expectField: &fmverification.AIResult{Consumed: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockConfbridge := confbridgehandler.NewMockConfbridgeHandler(mc)
			h := &callHandler{reqHandler: mockReq, db: mockDB, notifyHandler: mockNotify, utilHandler: mockUtil, confbridgeHandler: mockConfbridge}

			hook := test.NewGlobal()
			level := logrus.GetLevel()
			logrus.SetLevel(logrus.DebugLevel)
			defer func() {
				logrus.SetLevel(level)
				logrus.StandardLogger().ReplaceHooks(logrus.LevelHooks{})
			}()

			ctx := context.Background()
			pressed := time.Date(2026, 12, 29, 1, 2, 3, 0, time.UTC)
			c := &call.Call{
				Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222"), CustomerID: uuid.FromStringOrNil("33333333-3333-4333-8333-333333333333")},
				Action: fmaction.Action{
					Type:   fmaction.TypeConfbridgeJoin,
					Option: map[string]any{"confbridge_id": confbridgeID.String()},
				},
			}
			cn := &channel.Channel{ID: "channel"}

			mockDB.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(c, nil)
			if tt.option != nil {
				c.Action.Option = tt.option
			} else {
				mockConfbridge.EXPECT().Get(ctx, confbridgeID).Return(&confbridge.Confbridge{ReferenceType: tt.referenceType}, tt.confbridgeErr)
			}
			if tt.expectAsk {
				mockReq.EXPECT().FlowV1VerificationDigit(ctx, c.CustomerID, c.ID, "7", &pressed).Return(tt.result, tt.digitErr)
			}
			mockUtil.EXPECT().UUIDCreate().Return(uuid.Nil)
			mockUtil.EXPECT().TimeNow().Return(&pressed)
			mockNotify.EXPECT().PublishEvent(ctx, dtmf.EventTypeDTMFReceived, &dtmf.DTMF{
				Identity:     commonidentity.Identity{CustomerID: c.CustomerID},
				CallID:       c.ID,
				Digit:        "7",
				Duration:     100,
				Verification: tt.expectField,
				TMCreate:     &pressed,
			})
			if tt.expectField == nil {
				mockReq.EXPECT().FlowV1VariableSetVariable(ctx, c.ActiveflowID, map[string]string{variableCallDigits: "7"}).Return(nil)
			}

			if err := h.digitsReceived(ctx, cn, "7", 100, &pressed); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			for _, entry := range hook.AllEntries() {
				for key, value := range entry.Data {
					if key == "digit" || key == "digits" || value == "7" {
						t.Errorf("a log field holds the key. field: %s, message: %s", key, entry.Message)
					}
				}
				if strings.Contains(entry.Message, "digits: 7") || strings.Contains(entry.Message, "digit: 7") {
					t.Errorf("a log message holds the key: %s", entry.Message)
				}
			}
		})
	}
}
