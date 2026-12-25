package trunkhandler

import (
	"context"
	"reflect"
	"testing"

	bmaccount "monorepo/bin-billing-manager/models/account"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-registrar-manager/models/common"
	"monorepo/bin-registrar-manager/models/sipauth"
	"monorepo/bin-registrar-manager/models/trunk"
	"monorepo/bin-registrar-manager/pkg/dbhandler"
)

func Test_Create(t *testing.T) {

	type test struct {
		name string

		customerID uuid.UUID
		trunkName  string
		detail     string
		domainName string
		authTypes  []sipauth.AuthType
		username   string
		password   string
		allowedIPs []string

		responseUUID  uuid.UUID
		responseTrunk *trunk.Trunk

		expectFilters map[string]string
		expectTrunk   *trunk.Trunk
		expectSIPAuth *sipauth.SIPAuth
	}

	tests := []test{
		{
			name: "normal",

			customerID: uuid.FromStringOrNil("202b2592-8967-11ec-aeab-3336a440f2c1"),
			trunkName:  "test name",
			detail:     "test detail",
			domainName: "test-domain",
			authTypes:  []sipauth.AuthType{sipauth.AuthTypeBasic, sipauth.AuthTypeIP},
			username:   "testusername",
			password:   "testpassword",
			allowedIPs: []string{
				"1.2.3.4",
			},

			responseUUID: uuid.FromStringOrNil("1e9d3fb8-5228-11ee-a4d1-f34adf6b433e"),
			responseTrunk: &trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1e9d3fb8-5228-11ee-a4d1-f34adf6b433e"),
				},
				AuthTypes: []sipauth.AuthType{sipauth.AuthTypeBasic, sipauth.AuthTypeIP},
				Realm:     "test-domain.trunk.voipbin.net",
				Username:  "testusername",
				Password:  "testpassword",
				AllowedIPs: []string{
					"1.2.3.4",
				},
			},

			expectFilters: map[string]string{
				"deleted":     "false",
				"domain_name": "test-domain",
			},
			expectTrunk: &trunk.Trunk{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("1e9d3fb8-5228-11ee-a4d1-f34adf6b433e"),
					CustomerID: uuid.FromStringOrNil("202b2592-8967-11ec-aeab-3336a440f2c1"),
				},
				Name:       "test name",
				Detail:     "test detail",
				DomainName: "test-domain",
				AuthTypes:  []sipauth.AuthType{sipauth.AuthTypeBasic, sipauth.AuthTypeIP},
				Realm:      "test-domain.trunk.voipbin.net",
				Username:   "testusername",
				Password:   "testpassword",
				AllowedIPs: []string{
					"1.2.3.4",
				},
			},
			expectSIPAuth: &sipauth.SIPAuth{
				ID:            uuid.FromStringOrNil("1e9d3fb8-5228-11ee-a4d1-f34adf6b433e"),
				ReferenceType: sipauth.ReferenceTypeTrunk,
				AuthTypes:     []sipauth.AuthType{sipauth.AuthTypeBasic, sipauth.AuthTypeIP},
				Realm:         "test-domain.trunk.voipbin.net",
				Username:      "testusername",
				Password:      "testpassword",
				AllowedIPs: []string{
					"1.2.3.4",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			mc := gomock.NewController(t)
			defer mc.Finish()

			mockUtil := utilhandler.NewMockUtilHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockDBBin := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			h := &trunkHandler{
				utilHandler:   mockUtil,
				reqHandler:    mockReq,
				db:            mockDBBin,
				notifyHandler: mockNotify,
			}
			ctx := context.Background()

			defer common.ResetBaseDomainNamesForTest()
			if errSet := common.SetBaseDomainNames("registrar.voipbin.net", "trunk.voipbin.net"); errSet != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", errSet)
			}

			mockReq.EXPECT().BillingV1AccountIsValidResourceLimitByCustomerID(ctx, tt.customerID, bmaccount.ResourceTypeTrunk).Return(true, nil)
			mockDBBin.EXPECT().TrunkGetByDomainName(ctx, tt.domainName).Return(nil, dbhandler.ErrNotFound)
			mockUtil.EXPECT().UUIDCreate().Return(tt.responseUUID)
			mockDBBin.EXPECT().TrunkCreate(ctx, tt.expectTrunk)
			mockDBBin.EXPECT().TrunkGet(ctx, tt.expectTrunk.ID).Return(tt.responseTrunk, nil)
			mockDBBin.EXPECT().SIPAuthCreate(ctx, tt.expectSIPAuth).Return(nil)
			mockNotify.EXPECT().PublishEvent(ctx, trunk.EventTypeTrunkCreated, tt.responseTrunk.WithoutPassword())

			res, err := h.Create(ctx, tt.customerID, tt.trunkName, tt.detail, tt.domainName, tt.authTypes, tt.username, tt.password, tt.allowedIPs)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.responseTrunk, res) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.responseTrunk, res)
			}
		})
	}
}

func Test_Get(t *testing.T) {

	type test struct {
		name string

		id uuid.UUID

		responseTrunk *trunk.Trunk
	}

	tests := []test{
		{
			"normal",
			uuid.FromStringOrNil("a27578e6-756f-45e4-88f0-d97e725f4507"),

			&trunk.Trunk{
				Identity: commonidentity.Identity{
					CustomerID: uuid.FromStringOrNil("a27578e6-756f-45e4-88f0-d97e725f4507"),
				},
			},
		},
	}

	for _, tt := range tests {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDBBin := dbhandler.NewMockDBHandler(mc)
		mockNotify := notifyhandler.NewMockNotifyHandler(mc)
		h := &trunkHandler{
			db:            mockDBBin,
			notifyHandler: mockNotify,
		}
		ctx := context.Background()

		mockDBBin.EXPECT().TrunkGet(ctx, tt.id).Return(tt.responseTrunk, nil)
		res, err := h.Get(ctx, tt.id)
		if err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}

		if !reflect.DeepEqual(tt.responseTrunk, res) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.responseTrunk, res)
		}
	}
}

func Test_List(t *testing.T) {

	tests := []struct {
		name string

		size    uint64
		token   string
		filters map[trunk.Field]any

		responseGets []*trunk.Trunk
		expectRes    []*trunk.Trunk
	}{
		{
			"normal",

			10,
			"2020-05-03T21:35:02.809Z",
			map[trunk.Field]any{
				trunk.FieldDeleted:    false,
				trunk.FieldCustomerID: uuid.FromStringOrNil("aa2be0f0-5234-11ee-960c-43d098822966"),
			},

			[]*trunk.Trunk{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("ab7dcb80-5234-11ee-a234-f7fd070d72e4"),
					},
				},
			},
			[]*trunk.Trunk{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("ab7dcb80-5234-11ee-a234-f7fd070d72e4"),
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
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)

			h := &trunkHandler{
				reqHandler:    mockReq,
				db:            mockDB,
				notifyHandler: mockNotify,
			}
			ctx := context.Background()

			mockDB.EXPECT().TrunkList(ctx, tt.size, tt.token, tt.filters).Return(tt.responseGets, nil)

			res, err := h.List(ctx, tt.token, tt.size, tt.filters)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}

		})
	}
}

func Test_GetByDomainName(t *testing.T) {

	type test struct {
		name string

		domainName string

		responseTrunk *trunk.Trunk
		expectRes     *trunk.Trunk
	}

	tests := []test{
		{
			"normal",

			"test",

			&trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("efce1da4-cdc6-11ee-8fd0-93756984748c"),
				},
			},

			&trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("efce1da4-cdc6-11ee-8fd0-93756984748c"),
				},
			},
		},
	}

	for _, tt := range tests {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDBBin := dbhandler.NewMockDBHandler(mc)
		mockNotify := notifyhandler.NewMockNotifyHandler(mc)
		h := &trunkHandler{
			db:            mockDBBin,
			notifyHandler: mockNotify,
		}
		ctx := context.Background()

		mockDBBin.EXPECT().TrunkGetByDomainName(ctx, tt.domainName).Return(tt.responseTrunk, nil)
		res, err := h.GetByDomainName(ctx, tt.domainName)
		if err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}

		if !reflect.DeepEqual(tt.expectRes, res) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
		}
	}
}

func Test_Update(t *testing.T) {

	type test struct {
		name string

		id     uuid.UUID
		fields map[trunk.Field]any

		responseTrunk       *trunk.Trunk
		expectSIPAuthFields map[sipauth.Field]any
	}

	tests := []test{
		{
			"test normal",

			uuid.FromStringOrNil("80a7dd20-5229-11ee-bf8c-a3fb6b428056"),
			map[trunk.Field]any{
				trunk.FieldName:       "update name",
				trunk.FieldDetail:     "update detail",
				trunk.FieldAuthTypes:  []sipauth.AuthType{sipauth.AuthTypeBasic},
				trunk.FieldUsername:   "updateusername",
				trunk.FieldPassword:   "updatepassword",
				trunk.FieldAllowedIPs: []string{"1.2.3.4"},
			},

			&trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("80a7dd20-5229-11ee-bf8c-a3fb6b428056"),
				},
			},

			map[sipauth.Field]any{
				sipauth.FieldAuthTypes:  []sipauth.AuthType{sipauth.AuthTypeBasic},
				sipauth.FieldUsername:   "updateusername",
				sipauth.FieldPassword:   "updatepassword",
				sipauth.FieldAllowedIPs: []string{"1.2.3.4"},
			},
		},
	}

	for _, tt := range tests {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDBBin := dbhandler.NewMockDBHandler(mc)
		mockNotify := notifyhandler.NewMockNotifyHandler(mc)
		h := &trunkHandler{
			db:            mockDBBin,
			notifyHandler: mockNotify,
		}

		ctx := context.Background()

		mockDBBin.EXPECT().TrunkUpdate(ctx, tt.id, tt.fields).Return(nil)
		mockDBBin.EXPECT().TrunkGet(ctx, tt.responseTrunk.ID).Return(tt.responseTrunk, nil)
		mockDBBin.EXPECT().SIPAuthUpdate(ctx, tt.id, gomock.Any()).Return(nil)
		mockNotify.EXPECT().PublishEvent(ctx, trunk.EventTypeTrunkUpdated, tt.responseTrunk.WithoutPassword())
		_, err := h.Update(ctx, tt.id, tt.fields)
		if err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	}
}

func Test_Delete(t *testing.T) {

	type test struct {
		name string

		trunkID uuid.UUID

		responseTrunk *trunk.Trunk
		expectRes     *trunk.Trunk
	}

	tests := []test{
		{
			"test normal",

			uuid.FromStringOrNil("8a603afc-6f31-11eb-8ca1-0777f2a6f66e"),

			&trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("8a603afc-6f31-11eb-8ca1-0777f2a6f66e"),
				},
			},
			&trunk.Trunk{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("8a603afc-6f31-11eb-8ca1-0777f2a6f66e"),
				},
			},
		},
	}

	for _, tt := range tests {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDBBin := dbhandler.NewMockDBHandler(mc)
		mockNotify := notifyhandler.NewMockNotifyHandler(mc)
		h := &trunkHandler{
			db:            mockDBBin,
			notifyHandler: mockNotify,
		}
		ctx := context.Background()

		mockDBBin.EXPECT().TrunkDelete(ctx, tt.trunkID).Return(nil)
		mockDBBin.EXPECT().TrunkGet(ctx, tt.trunkID).Return(tt.responseTrunk, nil)
		mockDBBin.EXPECT().SIPAuthDelete(ctx, tt.responseTrunk.ID).Return(nil)
		mockNotify.EXPECT().PublishEvent(ctx, trunk.EventTypeTrunkDeleted, tt.responseTrunk)
		res, err := h.Delete(ctx, tt.trunkID)
		if err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}

		if !reflect.DeepEqual(tt.expectRes, res) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
		}
	}
}
