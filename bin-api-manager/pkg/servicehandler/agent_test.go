package servicehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"reflect"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	csaccesskey "monorepo/bin-customer-manager/models/accesskey"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/pkg/dbhandler"
)

func stringPtr(v string) *string { return &v }

func ringMethodPtr(v amagent.RingMethod) *amagent.RingMethod { return &v }

func Test_AgentCreate(t *testing.T) {

	tests := []struct {
		name string

		agent         *auth.AuthIdentity
		username      string
		password      string
		agentName     string
		detail        string
		webhookMethod string
		webhookURI    string
		ringMethod    amagent.RingMethod
		permission    amagent.Permission
		tagIDs        []uuid.UUID
		addresses     []commonaddress.Address

		response  *amagent.Agent
		expectRes *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("1ed3b04a-7ffa-11ec-a974-cbbe9a9538b3"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			"test1",
			"password1",
			"test1 name",
			"test1 detail",
			"",
			"",
			"ringall",
			0,
			[]uuid.UUID{},
			[]commonaddress.Address{},

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
				},
			},
		},
		{
			"have webhook",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("1ed3b04a-7ffa-11ec-a974-cbbe9a9538b3"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			"test1",
			"password1",
			"test1 name",
			"test1 detail",
			"POST",
			"test.com",
			"ringall",
			0,
			[]uuid.UUID{},
			[]commonaddress.Address{},

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3d39a6c2-79ae-11ec-8f44-6bc6091af769"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("3d39a6c2-79ae-11ec-8f44-6bc6091af769"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentCreate(ctx, 30000, tt.agent.CustomerID, tt.username, tt.password, tt.agentName, tt.detail, tt.ringMethod, tt.permission, tt.tagIDs, tt.addresses).Return(tt.response, nil)

			res, err := h.AgentCreate(ctx, tt.agent, tt.username, tt.password, tt.agentName, tt.detail, tt.ringMethod, tt.permission, tt.tagIDs, tt.addresses)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(*res, *tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", *tt.expectRes, *res)
			}
		})
	}
}

func Test_AgentCreate_Permission(t *testing.T) {

	customerID := uuid.FromStringOrNil("1ed3b04a-7ffa-11ec-a974-cbbe9a9538b3")

	agentIdentity := func(p amagent.Permission) *auth.AuthIdentity {
		return auth.NewAgentIdentity(&amagent.Agent{
			Identity: commonidentity.Identity{
				ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
				CustomerID: customerID,
			},
			Permission: p,
		})
	}

	customerAdmin := agentIdentity(amagent.PermissionCustomerAdmin)
	customerManager := agentIdentity(amagent.PermissionCustomerManager)
	customerAgent := agentIdentity(amagent.PermissionCustomerAgent)
	projectSuperAdmin := agentIdentity(amagent.PermissionProjectSuperAdmin)
	accesskey := auth.NewAccesskeyIdentity(&csaccesskey.Accesskey{CustomerID: customerID})
	delegate := auth.NewDelegateIdentity(&auth.DelegateScope{CustomerID: customerID})
	direct := auth.NewDirectIdentity(&auth.DirectScope{CustomerID: customerID})

	projectLevel := []amagent.Permission{1, 2, 4, 8, 15, 33, 34, 65535}
	customerLevel := []amagent.Permission{0, 16, 32, 64, 240}
	allPermissions := append(append([]amagent.Permission{}, projectLevel...), customerLevel...)

	type test struct {
		name       string
		identity   *auth.AuthIdentity
		permission amagent.Permission
		expectErr  error
	}
	tests := []test{}
	add := func(caller string, a *auth.AuthIdentity, perms []amagent.Permission, expectErr error) {
		for _, p := range perms {
			tests = append(tests, test{fmt.Sprintf("%s permission %d", caller, p), a, p, expectErr})
		}
	}
	for _, caller := range []struct {
		name     string
		identity *auth.AuthIdentity
	}{
		{"customer admin", customerAdmin},
		{"customer manager", customerManager},
		{"accesskey", accesskey},
		{"delegate", delegate},
	} {
		add(caller.name, caller.identity, projectLevel, serviceerrors.ErrPermissionDenied)
		add(caller.name, caller.identity, customerLevel, nil)
	}
	// a project level bit other than super admin does not allow setting project level permission.
	add("customer admin with project bit", agentIdentity(amagent.PermissionCustomerAdmin|0x0002), projectLevel, serviceerrors.ErrPermissionDenied)
	add("project super admin", projectSuperAdmin, allPermissions, nil)
	add("customer agent", customerAgent, allPermissions, serviceerrors.ErrPermissionDenied)
	add("direct", direct, allPermissions, serviceerrors.ErrDirectAccessNotSupported)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
			}
			ctx := context.Background()

			// without an expectation, any call to the mock fails the test.
			if tt.expectErr == nil {
				mockReq.EXPECT().AgentV1AgentCreate(ctx, 30000, customerID, "test1", "password1", "name", "detail", amagent.RingMethod(amagent.RingMethodRingAll), tt.permission, []uuid.UUID{}, []commonaddress.Address{}).Return(&amagent.Agent{}, nil)
			}

			_, err := h.AgentCreate(ctx, tt.identity, "test1", "password1", "name", "detail", amagent.RingMethodRingAll, tt.permission, []uuid.UUID{}, []commonaddress.Address{})
			if !stderrors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_AgentGet(t *testing.T) {

	tests := []struct {
		name string

		agent   *auth.AuthIdentity
		agentID uuid.UUID

		response  *amagent.Agent
		expectRes *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("450c8f6a-5067-11ec-bda4-039a4b9a1158"),

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}
			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.response, nil)

			res, err := h.AgentGet(ctx, tt.agent, tt.agentID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_AgentList(t *testing.T) {

	tests := []struct {
		name string

		agent         *auth.AuthIdentity
		size          uint64
		token         string
		filters       map[string]string
		expectFilters map[amagent.Field]any

		response  []amagent.Agent
		expectRes []*amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			10,
			"2020-09-20T03:23:20.995000Z",
			map[string]string{
				"deleted": "false",
			},
			map[amagent.Field]any{
				amagent.FieldDeleted: false,
			},

			[]amagent.Agent{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					},
				},
			},
			[]*amagent.WebhookMessage{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					},
				},
			},
		},
		{
			"2 agents",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			10,
			"2020-09-20T03:23:20.995000Z",
			map[string]string{
				"deleted": "false",
			},
			map[amagent.Field]any{
				amagent.FieldDeleted: false,
			},

			[]amagent.Agent{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("c0f620ee-4fbf-11ec-87b2-7372cbac1bb0"),
					},
				},
			},
			[]*amagent.WebhookMessage{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("c0f620ee-4fbf-11ec-87b2-7372cbac1bb0"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentList(ctx, tt.token, tt.size, tt.expectFilters).Return(tt.response, nil)

			res, err := h.AgentList(ctx, tt.agent, tt.size, tt.token, tt.filters)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect:%v\ngot:%v\n", tt.expectRes, res)
			}
		})
	}
}

func TestAgentDelete(t *testing.T) {

	tests := []struct {
		name string

		agent   *auth.AuthIdentity
		agentID uuid.UUID

		resAgentGet *amagent.Agent
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.resAgentGet, nil)
			mockReq.EXPECT().AgentV1AgentDelete(ctx, tt.agentID).Return(&amagent.Agent{}, nil)

			_, err := h.AgentDelete(ctx, tt.agent, tt.agentID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

		})
	}
}

func Test_AgentUpdate(t *testing.T) {

	tests := []struct {
		name string

		agent      *auth.AuthIdentity
		agentID    uuid.UUID
		agentName  *string
		detail     *string
		ringMethod *amagent.RingMethod

		resAgentGet *amagent.Agent
		resAgentPut *amagent.Agent
		expectRes   *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),
			stringPtr("test1"),
			stringPtr("detail"),
			ringMethodPtr(amagent.RingMethodRingAll),

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.resAgentGet, nil)
			mockReq.EXPECT().AgentV1AgentUpdate(ctx, tt.agentID, tt.agentName, tt.detail, tt.ringMethod).Return(tt.resAgentPut, nil)

			res, err := h.AgentUpdate(ctx, tt.agent, tt.agentID, tt.agentName, tt.detail, tt.ringMethod)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}

		})
	}
}

func Test_AgentUpdateAddresses(t *testing.T) {

	tests := []struct {
		name string

		agent     *auth.AuthIdentity
		agentID   uuid.UUID
		addresses []commonaddress.Address

		responseAgent *amagent.Agent
		expectRes     *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),
			[]commonaddress.Address{
				{
					Type:   commonaddress.TypeTel,
					Target: "+821021656521",
				},
			},

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.responseAgent, nil)
			mockReq.EXPECT().AgentV1AgentUpdateAddresses(ctx, tt.agentID, tt.addresses).Return(tt.responseAgent, nil)

			res, err := h.AgentUpdateAddresses(ctx, tt.agent, tt.agentID, tt.addresses)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_AgentUpdateTagIDs(t *testing.T) {

	tests := []struct {
		name string

		agent   *auth.AuthIdentity
		agentID uuid.UUID
		tagIDs  []uuid.UUID

		responseAgent *amagent.Agent
		expectRes     *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),
			[]uuid.UUID{
				uuid.FromStringOrNil("29d3e984-5065-11ec-ad4e-5765fa1c5b55"),
			},

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.responseAgent, nil)
			mockReq.EXPECT().AgentV1AgentUpdateTagIDs(ctx, tt.agentID, tt.tagIDs).Return(tt.responseAgent, nil)

			res, err := h.AgentUpdateTagIDs(ctx, tt.agent, tt.agentID, tt.tagIDs)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.expectRes, res) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_AgentUpdateStatus(t *testing.T) {

	tests := []struct {
		name string

		agent   *auth.AuthIdentity
		agentID uuid.UUID
		status  amagent.Status

		responseAgent *amagent.Agent
		expectRes     *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),
			amagent.StatusAvailable,

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.responseAgent, nil)
			mockReq.EXPECT().AgentV1AgentUpdateStatus(ctx, tt.agentID, amagent.Status(tt.status)).Return(tt.responseAgent, nil)

			res, err := h.AgentUpdateStatus(ctx, tt.agent, tt.agentID, tt.status)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_AgentUpdatePermission(t *testing.T) {

	tests := []struct {
		name string

		agent      *auth.AuthIdentity
		agentID    uuid.UUID
		permission amagent.Permission

		responseAgent *amagent.Agent
		expectRes     *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("14003656-8e5e-11ee-b952-0ff7940c8c0e"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("97508ea4-4fc0-11ec-b4fb-e7721649d9b8"),
			amagent.PermissionCustomerAdmin,

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b3216dac-4fba-11ec-8551-5b4f1596d5f9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}

			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.responseAgent, nil)
			mockReq.EXPECT().AgentV1AgentUpdatePermission(ctx, tt.agentID, tt.permission).Return(tt.responseAgent, nil)

			res, err := h.AgentUpdatePermission(ctx, tt.agent, tt.agentID, tt.permission)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_AgentUpdatePassword(t *testing.T) {

	tests := []struct {
		name string

		agent    *auth.AuthIdentity
		agentID  uuid.UUID
		password string

		responseAgent *amagent.Agent
		expectRes     *amagent.WebhookMessage
	}{
		{
			"normal",
			auth.NewAgentIdentity(&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b1d714c0-d3ce-11ee-9b07-b791568f3fa9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
				Permission: amagent.PermissionCustomerAdmin,
			}),
			uuid.FromStringOrNil("b1d714c0-d3ce-11ee-9b07-b791568f3fa9"),
			"update password",

			&amagent.Agent{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b1d714c0-d3ce-11ee-9b07-b791568f3fa9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
			&amagent.WebhookMessage{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("b1d714c0-d3ce-11ee-9b07-b791568f3fa9"),
					CustomerID: uuid.FromStringOrNil("51639bbe-8e5e-11ee-afc4-4fbef5d3d983"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			h := serviceHandler{
				reqHandler: mockReq,
				dbHandler:  mockDB,
			}
			ctx := context.Background()

			mockReq.EXPECT().AgentV1AgentGet(ctx, tt.agentID).Return(tt.responseAgent, nil)
			mockReq.EXPECT().AgentV1AgentUpdatePassword(ctx, 30000, tt.agentID, tt.password).Return(tt.responseAgent, nil)

			res, err := h.AgentUpdatePassword(ctx, tt.agent, tt.agentID, tt.password)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectRes, res)
		})
	}
}

func Test_convertAgentFilters_TagIDs(t *testing.T) {
	type test struct {
		name    string
		filters map[string]string

		expectRes map[amagent.Field]any
		expectErr bool
	}

	tests := []test{
		{
			name: "tag_ids absent -- no filter, other filters pass through",
			filters: map[string]string{
				"deleted": "false",
			},
			expectRes: map[amagent.Field]any{
				amagent.FieldDeleted: false,
			},
		},
		{
			name: "tag_ids present and normalized -- uppercase input becomes lowercase on the wire",
			filters: map[string]string{
				"tag_ids": "5D443CFE-0000-11EE-0000-000000000000,4FC21D6C-0000-11EE-0000-000000000000",
				"deleted": "false",
			},
			expectRes: map[amagent.Field]any{
				amagent.FieldTagIDs:  "5d443cfe-0000-11ee-0000-000000000000,4fc21d6c-0000-11ee-0000-000000000000",
				amagent.FieldDeleted: false,
			},
		},
		{
			name: "tag_ids present but empty -- rejected",
			filters: map[string]string{
				"tag_ids": "",
			},
			expectErr: true,
		},
		{
			name: "tag_ids present but garbage -- rejected",
			filters: map[string]string{
				"tag_ids": ",",
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &serviceHandler{}

			// snapshot the input map so we can assert it wasn't mutated
			inputCopy := make(map[string]string, len(tt.filters))
			for k, v := range tt.filters {
				inputCopy[k] = v
			}

			res, err := h.convertAgentFilters(tt.filters)

			if !reflect.DeepEqual(tt.filters, inputCopy) {
				t.Errorf("Wrong match. convertAgentFilters must not mutate the caller's filters map.\nexpect: %v\ngot: %v", inputCopy, tt.filters)
			}

			if tt.expectErr {
				if err == nil {
					t.Errorf("Wrong match. expect: error, got: ok (res: %v)", res)
				}
				return
			}

			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}
