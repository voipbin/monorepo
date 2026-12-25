package agenthandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"

	"monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-agent-manager/pkg/dbhandler"
)

// Test_UpdateBasicInfo_ringMethod verifies that only the known ring methods and
// the stored value are accepted.
func Test_UpdateBasicInfo_ringMethod(t *testing.T) {
	id := uuid.FromStringOrNil("8a000000-0000-0000-0000-000000000001")

	tests := []struct {
		name       string
		stored     agent.RingMethod
		ringMethod agent.RingMethod
		ok         bool
	}{
		{"ringall", "", agent.RingMethodRingAll, true},
		{"linear", agent.RingMethodRingAll, agent.RingMethodLinear, true},
		{"the stored value", "random", "random", true},
		{"the stored empty value", "", "", true},
		{"another value", agent.RingMethodRingAll, "random", false},
		{"empty over a stored value", agent.RingMethodRingAll, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &agentHandler{db: mockDB, notifyHandler: mockNotify}

			res := &agent.Agent{Identity: commonidentity.Identity{ID: id}, RingMethod: tt.stored}
			mockDB.EXPECT().AgentGet(gomock.Any(), id).Return(res, nil).AnyTimes()
			if tt.ok {
				mockDB.EXPECT().AgentUpdate(gomock.Any(), id, map[agent.Field]any{agent.FieldRingMethod: tt.ringMethod}).Return(nil)
				mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
				mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			}

			_, err := h.UpdateBasicInfo(context.Background(), id, nil, nil, &tt.ringMethod)
			if tt.ok {
				if err != nil {
					t.Errorf("UpdateBasicInfo() error = %v", err)
				}
				return
			}
			var ve *cerrors.VoipbinError
			if !errors.As(err, &ve) || ve.Reason != "INVALID_RING_METHOD" {
				t.Errorf("UpdateBasicInfo() error = %v, want INVALID_RING_METHOD", err)
			}
		})
	}
}

// Test_UpdatePermission_keepsAdmin verifies that the only-admin check runs only
// for a change that loses admin rights.
func Test_UpdatePermission_keepsAdmin(t *testing.T) {
	id := uuid.FromStringOrNil("8a000000-0000-0000-0000-000000000002")
	admin := &agent.Agent{Identity: commonidentity.Identity{ID: id}, Permission: agent.PermissionCustomerAdmin}

	tests := []struct {
		name       string
		permission agent.Permission
		ok         bool
	}{
		{"admin and manager", agent.PermissionCustomerAdmin | agent.PermissionCustomerManager, true},
		{"admin and agent", agent.PermissionCustomerAdmin | agent.PermissionCustomerAgent, true},
		{"project super admin", agent.PermissionProjectSuperAdmin, true},
		{"manager", agent.PermissionCustomerManager, false},
		{"none", agent.PermissionNone, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &agentHandler{db: mockDB, notifyHandler: mockNotify}

			mockDB.EXPECT().AgentGet(gomock.Any(), id).Return(admin, nil).AnyTimes()
			// the customer has no other admin
			mockDB.EXPECT().AgentList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return([]*agent.Agent{admin}, nil).AnyTimes()
			if tt.ok {
				mockDB.EXPECT().AgentSetPermission(gomock.Any(), id, tt.permission).Return(nil)
				mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
				mockNotify.EXPECT().PublishEvent(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			}

			_, err := h.UpdatePermission(context.Background(), id, tt.permission)
			if (err == nil) != tt.ok {
				t.Errorf("UpdatePermission() error = %v, want ok: %v", err, tt.ok)
			}
		})
	}
}
