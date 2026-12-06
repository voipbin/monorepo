package confbridgehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
)

func Test_ExternalMediaStart(t *testing.T) {

	tests := []struct {
		name string

		id              uuid.UUID
		externalMediaID uuid.UUID
		externalHost    string
		encapsulation   externalmedia.Encapsulation
		transport       externalmedia.Transport
		transportData   string
		connectionType  string
		format          string

		responseCall          *confbridge.Confbridge
		responseExternalMedia *externalmedia.ExternalMedia
	}{
		{
			name: "normal",

			id:              uuid.FromStringOrNil("45c1a114-996f-11ed-b089-575b5e0a4a0d"),
			externalMediaID: uuid.FromStringOrNil("620b555c-b332-11ef-af24-271a7cd9ab2a"),
			externalHost:    "example.com",
			encapsulation:   externalmedia.EncapsulationRTP,
			transport:       externalmedia.TransportUDP,
			connectionType:  "client",
			format:          "ulaw",

			responseCall: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("45c1a114-996f-11ed-b089-575b5e0a4a0d"),
				},
			},
			responseExternalMedia: &externalmedia.ExternalMedia{
				ID: uuid.FromStringOrNil("ae01d90e-96e2-11ed-8b03-f31329c0298c"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockExternal := externalmediahandler.NewMockExternalMediaHandler(mc)

			h := &confbridgeHandler{
				utilHandler:          mockUtil,
				reqHandler:           mockReq,
				db:                   mockDB,
				externalMediaHandler: mockExternal,
			}

			ctx := context.Background()

			mockDB.EXPECT().ConfbridgeGet(ctx, tt.responseCall.ID).Return(tt.responseCall, nil)
			mockExternal.EXPECT().Start(
				ctx,
				tt.externalMediaID,
				externalmedia.ReferenceTypeConfbridge,
				tt.id,
				tt.externalHost,
				tt.encapsulation,
				tt.transport,
				tt.transportData,
				tt.connectionType,
				tt.format,
				externalmedia.DirectionBoth,
				externalmedia.DirectionBoth,
			).Return(tt.responseExternalMedia, nil)
			mockDB.EXPECT().ConfbridgeAddExternalMediaID(ctx, tt.id, tt.responseExternalMedia.ID).Return(nil)
			mockDB.EXPECT().ConfbridgeGet(ctx, tt.id).Return(tt.responseCall, nil)

			res, err := h.ExternalMediaStart(
				ctx,
				tt.id,
				tt.externalMediaID,
				tt.externalHost,
				tt.encapsulation,
				tt.transport,
				tt.transportData,
				tt.connectionType,
				tt.format,
			)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.responseCall, res) {
				t.Errorf("Wrong match.\nexpect: %vgot: %v", tt.responseExternalMedia, res)
			}
		})
	}
}

func Test_ExternalMediaStop(t *testing.T) {

	tests := []struct {
		name string

		id              uuid.UUID
		externalMediaID uuid.UUID

		responseConfbridge    *confbridge.Confbridge
		responseExternalMedia *externalmedia.ExternalMedia
	}{
		{
			name: "normal",

			id:              uuid.FromStringOrNil("46086f68-996f-11ed-a311-3bbc19b864b5"),
			externalMediaID: uuid.FromStringOrNil("462aa10a-996f-11ed-8cd9-47103a32e558"),

			responseConfbridge: &confbridge.Confbridge{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("46086f68-996f-11ed-a311-3bbc19b864b5"),
				},
				ExternalMediaIDs: []uuid.UUID{uuid.FromStringOrNil("462aa10a-996f-11ed-8cd9-47103a32e558")},
			},
			responseExternalMedia: &externalmedia.ExternalMedia{
				ID: uuid.FromStringOrNil("462aa10a-996f-11ed-8cd9-47103a32e558"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockExternal := externalmediahandler.NewMockExternalMediaHandler(mc)

			h := &confbridgeHandler{
				reqHandler:           mockReq,
				db:                   mockDB,
				externalMediaHandler: mockExternal,
			}

			ctx := context.Background()

			mockDB.EXPECT().ConfbridgeGet(ctx, tt.id).Return(tt.responseConfbridge, nil)
			mockExternal.EXPECT().Stop(ctx, tt.externalMediaID).Return(&externalmedia.ExternalMedia{}, nil)
			mockDB.EXPECT().ConfbridgeGet(ctx, tt.id).Return(tt.responseConfbridge, nil)

			res, err := h.ExternalMediaStop(ctx, tt.id, tt.externalMediaID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.responseConfbridge, res) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.responseConfbridge, res)
			}
		})
	}
}

func Test_ExternalMediaStart_cleanup(t *testing.T) {
	id := uuid.FromStringOrNil("6a1f0c52-0d4e-4f8a-9b1c-2d3e4f5a6b71")
	externalMediaID := uuid.FromStringOrNil("6a1f0c52-0d4e-4f8a-9b1c-2d3e4f5a6b72")

	tests := []struct {
		name string

		addErr     error
		afterAdd   *confbridge.Confbridge
		stopErr    error
		expectFail bool
	}{
		{
			name:       "add fails, the started external media is stopped",
			addErr:     errors.New("db error"),
			expectFail: true,
		},
		{
			name: "add succeeds but the confbridge is terminating, the external media is stopped",
			afterAdd: &confbridge.Confbridge{
				Identity:         commonidentity.Identity{ID: id},
				Status:           confbridge.StatusTerminating,
				ExternalMediaIDs: []uuid.UUID{externalMediaID},
			},
			expectFail: true,
		},
		{
			name: "add succeeds but the confbridge is terminated, a failing stop still returns the error",
			afterAdd: &confbridge.Confbridge{
				Identity:         commonidentity.Identity{ID: id},
				Status:           confbridge.StatusTerminated,
				ExternalMediaIDs: []uuid.UUID{externalMediaID},
			},
			stopErr:    errors.New("channel not found"),
			expectFail: true,
		},
		{
			name: "add succeeds on a progressing confbridge, nothing is stopped",
			afterAdd: &confbridge.Confbridge{
				Identity:         commonidentity.Identity{ID: id},
				Status:           confbridge.StatusProgressing,
				ExternalMediaIDs: []uuid.UUID{externalMediaID},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockExternal := externalmediahandler.NewMockExternalMediaHandler(mc)

			h := &confbridgeHandler{
				db:                   mockDB,
				externalMediaHandler: mockExternal,
			}
			ctx := context.Background()

			before := &confbridge.Confbridge{
				Identity: commonidentity.Identity{ID: id},
				Status:   confbridge.StatusProgressing,
			}
			started := &externalmedia.ExternalMedia{ID: externalMediaID}

			mockDB.EXPECT().ConfbridgeGet(ctx, id).Return(before, nil)
			mockExternal.EXPECT().Start(
				ctx, externalMediaID, externalmedia.ReferenceTypeConfbridge, id, "INCOMING",
				externalmedia.EncapsulationNone, externalmedia.TransportWebsocket, "", "server", "slin",
				externalmedia.DirectionBoth, externalmedia.DirectionBoth,
			).Return(started, nil)
			mockDB.EXPECT().ConfbridgeAddExternalMediaID(ctx, id, externalMediaID).Return(tt.addErr)
			if tt.addErr == nil {
				mockDB.EXPECT().ConfbridgeGet(ctx, id).Return(tt.afterAdd, nil)
			}
			if tt.expectFail {
				// the cleanup runs on a context detached from the caller, so match any context.
				mockExternal.EXPECT().Stop(gomock.Any(), externalMediaID).Return(&externalmedia.ExternalMedia{}, tt.stopErr)
			}

			res, err := h.ExternalMediaStart(
				ctx, id, externalMediaID, "INCOMING",
				externalmedia.EncapsulationNone, externalmedia.TransportWebsocket, "", "server", "slin",
			)
			if tt.expectFail {
				if err == nil || res != nil {
					t.Errorf("Wrong match. expect: error, got res: %v, err: %v", res, err)
				}
				return
			}
			if err != nil || res == nil {
				t.Errorf("Wrong match. expect: ok, got res: %v, err: %v", res, err)
			}
		})
	}
}
