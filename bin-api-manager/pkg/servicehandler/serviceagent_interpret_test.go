package servicehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/dbhandler"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	csaccesskey "monorepo/bin-customer-manager/models/accesskey"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

var (
	saiCustomerID      = uuid.FromStringOrNil("11111111-0001-4000-8000-000000000001")
	saiOtherCustomerID = uuid.FromStringOrNil("11111111-0001-4000-8000-000000000002")
	saiAgentID         = uuid.FromStringOrNil("11111111-0002-4000-8000-000000000001")
	saiOtherAgentID    = uuid.FromStringOrNil("11111111-0002-4000-8000-000000000002")
	saiCallID          = uuid.FromStringOrNil("11111111-0003-4000-8000-000000000001")
	saiPeerCallID      = uuid.FromStringOrNil("11111111-0003-4000-8000-000000000002")
	saiGroupcallID     = uuid.FromStringOrNil("11111111-0004-4000-8000-000000000001")
	saiInterpretID     = uuid.FromStringOrNil("11111111-0005-4000-8000-000000000001")
	saiToken           = "2026-12-08T00:00:00.000000Z"
)

func saiAgent(perm amagent.Permission) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: saiAgentID, CustomerID: saiCustomerID},
		Permission: perm,
	})
}

// saiCall returns an own leg candidate: an incoming progressing call of the agent from an extension.
func saiCall(mod func(c *cmcall.Call)) *cmcall.Call {
	c := &cmcall.Call{
		Identity:  commonidentity.Identity{ID: saiCallID, CustomerID: saiCustomerID},
		Owner:     commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: saiAgentID},
		Status:    cmcall.StatusProgressing,
		Direction: cmcall.DirectionIncoming,
		Source:    commonaddress.Address{Type: commonaddress.TypeExtension, Target: "2001"},
	}
	if mod != nil {
		mod(c)
	}
	return c
}

func saiOutgoing(mod func(c *cmcall.Call)) *cmcall.Call {
	return saiCall(func(c *cmcall.Call) {
		c.Direction = cmcall.DirectionOutgoing
		c.Source = commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550100"}
		c.GroupcallID = saiGroupcallID
		if mod != nil {
			mod(c)
		}
	})
}

func saiGroupcall(mod func(g *cmgroupcall.Groupcall)) *cmgroupcall.Groupcall {
	g := &cmgroupcall.Groupcall{
		Identity:     commonidentity.Identity{ID: saiGroupcallID, CustomerID: saiCustomerID},
		Owner:        commonidentity.Owner{OwnerType: commonidentity.OwnerTypeAgent, OwnerID: saiAgentID},
		Destinations: []commonaddress.Address{{Type: commonaddress.TypeExtension, Target: "2001"}},
	}
	if mod != nil {
		mod(g)
	}
	return g
}

func saiNewHandler(t *testing.T) (*serviceHandler, *requesthandler.MockRequestHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockReq := requesthandler.NewMockRequestHandler(mc)
	return &serviceHandler{reqHandler: mockReq, dbHandler: dbhandler.NewMockDBHandler(mc)}, mockReq
}

// Test_serviceAgentInterpretLegOwned covers every branch of the own leg rule.
func Test_serviceAgentInterpretLegOwned(t *testing.T) {
	deleted := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	errRPC := errors.New("rpc failed")

	tests := []struct {
		name string

		agent  *auth.AuthIdentity
		callID uuid.UUID

		call    *cmcall.Call
		callErr error

		expectGroupcallGet bool
		groupcall          *cmgroupcall.Groupcall
		groupcallErr       error

		skipCallGet bool

		expectErr error
	}{
		// accepted
		{name: "accept: incoming call from the own extension", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID, call: saiCall(nil)},
		{name: "accept: incoming call from an agent source", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Source.Type = commonaddress.TypeAgent })},
		{name: "accept: outgoing call of an agent groupcall", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) {
				g.Destinations = []commonaddress.Address{{Type: commonaddress.TypeAgent, Target: saiAgentID.String()}}
			})},
		{name: "accept: queue path, call under the nested extension groupcall", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true, groupcall: saiGroupcall(nil)},
		{name: "accept: customer admin who owns the leg", agent: saiAgent(amagent.PermissionCustomerAdmin), callID: saiCallID, call: saiCall(nil)},

		// denied: the call
		{name: "deny: call id is nil", agent: saiAgent(amagent.PermissionCustomerAgent), callID: uuid.Nil, skipCallGet: true, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call does not exist", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID, callErr: errRPC, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call is deleted", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.TMDelete = &deleted }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call of another customer", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.CustomerID = saiOtherCustomerID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call of another customer for the project super admin (explicit customer comparison)", agent: saiAgent(amagent.PermissionProjectSuperAdmin), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.CustomerID = saiOtherCustomerID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: leg of another agent", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.OwnerID = saiOtherAgentID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: customer leg without owner", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Owner = commonidentity.Owner{} }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: the peer call id of an own call (customer leg)", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiPeerCallID,
			call: saiCall(func(c *cmcall.Call) {
				c.ID = saiPeerCallID
				c.Owner = commonidentity.Owner{}
				c.Source.Type = commonaddress.TypeTel
			}), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: owner id matches but owner type is none", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.OwnerType = commonidentity.OwnerTypeNone }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call is ringing", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Status = cmcall.StatusRinging }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call is hung up", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Status = cmcall.StatusHangup }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: call has no direction", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Direction = "" }), expectErr: serviceerrors.ErrPermissionDenied},

		// denied: incoming source allowlist
		{name: "deny: incoming call from a tel source", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Source.Type = commonaddress.TypeTel }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: incoming call from a sip source", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Source.Type = commonaddress.TypeSIP }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: incoming call from a source without type", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiCall(func(c *cmcall.Call) { c.Source = commonaddress.Address{} }), expectErr: serviceerrors.ErrPermissionDenied},

		// denied: outgoing groupcall rule
		{name: "deny: outgoing call without groupcall (owner from a registered tel address)", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(func(c *cmcall.Call) { c.GroupcallID = uuid.Nil }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall cannot be read", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true, groupcallErr: errRPC, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall of another customer", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) { g.CustomerID = saiOtherCustomerID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall without owner", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) { g.Owner = commonidentity.Owner{} }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall of another agent", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) { g.OwnerID = saiOtherAgentID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall that dials a tel destination", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) {
				g.Destinations = []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+15550101"}}
			}), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall that dials a sip destination", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) {
				g.Destinations = []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "sip:x@example.com"}}
			}), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall with a mixed destination list", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) {
				g.Destinations = append(g.Destinations, commonaddress.Address{Type: commonaddress.TypeTel, Target: "+15550101"})
			}), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: groupcall without destinations", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID,
			call: saiOutgoing(nil), expectGroupcallGet: true,
			groupcall: saiGroupcall(func(g *cmgroupcall.Groupcall) { g.Destinations = nil }), expectErr: serviceerrors.ErrPermissionDenied},

		// denied: identity
		{name: "auth: direct identity", agent: auth.NewDirectIdentity(&auth.DirectScope{CustomerID: saiCustomerID}), callID: saiCallID, skipCallGet: true, expectErr: serviceerrors.ErrAuthenticationRequired},
		{name: "auth: accesskey identity", agent: auth.NewAccesskeyIdentity(&csaccesskey.Accesskey{ID: saiAgentID, CustomerID: saiCustomerID}), callID: saiCallID, skipCallGet: true, expectErr: serviceerrors.ErrAuthenticationRequired},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockReq := saiNewHandler(t)
			ctx := context.Background()

			if !tt.skipCallGet {
				mockReq.EXPECT().CallV1CallGet(ctx, tt.callID).Return(tt.call, tt.callErr)
			}
			if tt.expectGroupcallGet {
				mockReq.EXPECT().CallV1GroupcallGet(ctx, saiGroupcallID).Return(tt.groupcall, tt.groupcallErr)
			}

			res, err := h.serviceAgentInterpretLegOwned(ctx, tt.agent, tt.callID)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr == nil && (res == nil || res.ID != tt.call.ID) {
				t.Errorf("Wrong result. got: %v", res)
			}
			if tt.expectErr != nil && res != nil {
				t.Errorf("A denied request must not return a call. got: %v", res)
			}
		})
	}
}

func Test_ServiceAgentInterpretCreate(t *testing.T) {
	errRPC := errors.New("rpc failed")

	tests := []struct {
		name string

		opts      interpret.Options
		responses *interpret.Interpret // answer of interpret-manager
		createErr error
		stopErr   error

		expectStop bool
		expectErr  error
	}{
		{
			name:      "direction in with voice is passed and returned",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, VoiceID: "voice-in"},
			responses: &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, Direction: interpret.DirectionIn, VoiceID: "voice-in"},
		},
		{
			name:      "direction both is passed",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, VoiceID: "voice-in", PeerVoiceID: "voice-out"},
			responses: &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, Direction: interpret.DirectionBoth},
		},
		{
			name:      "direction out is passed",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionOut},
			responses: &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, Direction: interpret.DirectionOut},
		},
		{
			name:      "omitted direction and an empty response direction are both out",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES"},
			responses: &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}},
		},
		{
			name:       "old interpret-manager ignored the direction in: the row is stopped",
			opts:       interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, VoiceID: "voice-in"},
			responses:  &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}},
			expectStop: true,
			expectErr:  serviceerrors.ErrServiceUnavailable,
		},
		{
			name:       "old interpret-manager ignored the direction both: the row is stopped",
			opts:       interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth},
			responses:  &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, Direction: interpret.DirectionOut},
			expectStop: true,
			expectErr:  serviceerrors.ErrServiceUnavailable,
		},
		{
			name:       "the stop failure does not hide the unavailable error",
			opts:       interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn},
			responses:  &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}},
			stopErr:    errRPC,
			expectStop: true,
			expectErr:  serviceerrors.ErrServiceUnavailable,
		},
		{
			name:      "interpret-manager error is returned",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES"},
			createErr: errRPC,
			expectErr: errRPC,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockReq := saiNewHandler(t)
			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(saiCall(nil), nil)
			mockReq.EXPECT().InterpretV1InterpretCreate(ctx, saiCustomerID, uuid.Nil, saiCallID, tt.opts).Return(tt.responses, tt.createErr)
			if tt.expectStop {
				mockReq.EXPECT().InterpretV1InterpretStop(ctx, saiInterpretID).Return(tt.responses, tt.stopErr)
			}

			res, err := h.ServiceAgentInterpretCreate(ctx, saiAgent(amagent.PermissionCustomerAgent), saiCallID, tt.opts)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr == nil && (res == nil || res.ID != saiInterpretID) {
				t.Errorf("Wrong result. got: %v", res)
			}
			if tt.expectErr == nil && res.Direction != tt.opts.Direction.Normalize() {
				t.Errorf("Wrong direction. expect: %v, got: %v", tt.opts.Direction.Normalize(), res.Direction)
			}
			if tt.expectErr != nil && res != nil {
				t.Errorf("An error must not return a result. got: %v", res)
			}
		})
	}
}

// Test_ServiceAgentInterpretCreate_denied: nothing is created when the leg is not the own leg.
func Test_ServiceAgentInterpretCreate_denied(t *testing.T) {
	h, mockReq := saiNewHandler(t)
	ctx := context.Background()

	mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(saiCall(func(c *cmcall.Call) { c.OwnerID = saiOtherAgentID }), nil)

	if _, err := h.ServiceAgentInterpretCreate(ctx, saiAgent(amagent.PermissionCustomerAgent), saiCallID, interpret.Options{}); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Wrong match. expect: ErrPermissionDenied, got: %v", err)
	}
}

func Test_ServiceAgentInterpret_byInterpretID(t *testing.T) {
	errRPC := errors.New("rpc failed")
	deleted := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	row := func(mod func(r *interpret.Interpret)) *interpret.Interpret {
		r := &interpret.Interpret{
			Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID},
			CallID:   saiCallID,
		}
		if mod != nil {
			mod(r)
		}
		return r
	}

	tests := []struct {
		name string

		agent  *auth.AuthIdentity
		row    *interpret.Interpret
		rowErr error

		expectCallGet bool
		call          *cmcall.Call
		callErr       error

		expectErr error
	}{
		{name: "accept: row of the own leg", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(nil), expectCallGet: true, call: saiCall(nil)},
		{name: "deny: row does not exist", agent: saiAgent(amagent.PermissionCustomerAgent), rowErr: errRPC, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: row is deleted", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(func(r *interpret.Interpret) { r.TMDelete = &deleted }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: row without call id", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(func(r *interpret.Interpret) { r.CallID = uuid.Nil }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: row of another customer", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(func(r *interpret.Interpret) { r.CustomerID = saiOtherCustomerID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: row of the other leg of the connect (customer leg)", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(nil), expectCallGet: true,
			call: saiCall(func(c *cmcall.Call) { c.Owner = commonidentity.Owner{}; c.Source.Type = commonaddress.TypeTel }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: row of the leg of another agent", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(nil), expectCallGet: true,
			call: saiCall(func(c *cmcall.Call) { c.OwnerID = saiOtherAgentID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: the call of the row is gone", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(nil), expectCallGet: true, callErr: errRPC, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "deny: the call of the row is not progressing", agent: saiAgent(amagent.PermissionCustomerAgent), row: row(nil), expectCallGet: true,
			call: saiCall(func(c *cmcall.Call) { c.Status = cmcall.StatusHangup }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "auth: accesskey identity", agent: auth.NewAccesskeyIdentity(&csaccesskey.Accesskey{ID: saiAgentID, CustomerID: saiCustomerID}), expectErr: serviceerrors.ErrAuthenticationRequired},
		{name: "auth: direct identity", agent: auth.NewDirectIdentity(&auth.DirectScope{CustomerID: saiCustomerID}), expectErr: serviceerrors.ErrAuthenticationRequired},
	}

	type operation struct {
		name string
		// expect registers the follow-up request that must happen only when the leg is accepted.
		expect func(mockReq *requesthandler.MockRequestHandler, ctx context.Context)
		run    func(h *serviceHandler, ctx context.Context, a *auth.AuthIdentity) error
	}
	operations := []operation{
		{
			name:   "get",
			expect: func(mockReq *requesthandler.MockRequestHandler, ctx context.Context) {},
			run: func(h *serviceHandler, ctx context.Context, a *auth.AuthIdentity) error {
				_, err := h.ServiceAgentInterpretGet(ctx, a, saiInterpretID)
				return err
			},
		},
		{
			name: "stop",
			expect: func(mockReq *requesthandler.MockRequestHandler, ctx context.Context) {
				mockReq.EXPECT().InterpretV1InterpretStop(ctx, saiInterpretID).Return(&interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID}}, nil)
			},
			run: func(h *serviceHandler, ctx context.Context, a *auth.AuthIdentity) error {
				_, err := h.ServiceAgentInterpretStop(ctx, a, saiInterpretID)
				return err
			},
		},
		{
			name: "utterances",
			expect: func(mockReq *requesthandler.MockRequestHandler, ctx context.Context) {
				mockReq.EXPECT().InterpretV1UtteranceList(ctx, saiInterpretID, saiToken, uint64(10)).Return([]utterance.Utterance{{Identity: commonidentity.Identity{ID: saiInterpretID}}}, nil)
			},
			run: func(h *serviceHandler, ctx context.Context, a *auth.AuthIdentity) error {
				res, err := h.ServiceAgentInterpretUtteranceList(ctx, a, saiInterpretID, 10, saiToken)
				if err == nil && len(res) != 1 {
					return errors.New("wrong utterance count")
				}
				return err
			},
		},
	}

	for _, op := range operations {
		for _, tt := range tests {
			t.Run(op.name+" "+tt.name, func(t *testing.T) {
				h, mockReq := saiNewHandler(t)
				ctx := context.Background()

				if tt.agent.IsAgent() {
					mockReq.EXPECT().InterpretV1InterpretGet(ctx, saiInterpretID).Return(tt.row, tt.rowErr)
				}
				if tt.expectCallGet {
					mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(tt.call, tt.callErr)
				}
				if tt.expectErr == nil {
					op.expect(mockReq, ctx)
				}

				err := op.run(h, ctx, tt.agent)
				if !errors.Is(err, tt.expectErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
				}
			})
		}
	}
}

func Test_ServiceAgentInterpretList(t *testing.T) {
	errRPC := errors.New("rpc failed")

	tests := []struct {
		name string

		agent  *auth.AuthIdentity
		callID uuid.UUID
		call   *cmcall.Call

		expectCallGet bool
		expectList    bool
		expectErr     error
	}{
		{name: "own leg", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID, call: saiCall(nil), expectCallGet: true, expectList: true},
		{name: "without call id", agent: saiAgent(amagent.PermissionCustomerAgent), callID: uuid.Nil, expectErr: serviceerrors.ErrPermissionDenied},
		{name: "leg of another agent", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID, expectCallGet: true,
			call: saiCall(func(c *cmcall.Call) { c.OwnerID = saiOtherAgentID }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "customer leg", agent: saiAgent(amagent.PermissionCustomerAgent), callID: saiCallID, expectCallGet: true,
			call: saiCall(func(c *cmcall.Call) { c.Owner = commonidentity.Owner{} }), expectErr: serviceerrors.ErrPermissionDenied},
		{name: "accesskey identity", agent: auth.NewAccesskeyIdentity(&csaccesskey.Accesskey{ID: saiAgentID, CustomerID: saiCustomerID}), callID: saiCallID, expectErr: serviceerrors.ErrAuthenticationRequired},
		{name: "direct identity", agent: auth.NewDirectIdentity(&auth.DirectScope{CustomerID: saiCustomerID}), callID: saiCallID, expectErr: serviceerrors.ErrAuthenticationRequired},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockReq := saiNewHandler(t)
			ctx := context.Background()

			if tt.expectCallGet {
				mockReq.EXPECT().CallV1CallGet(ctx, tt.callID).Return(tt.call, nil)
			}
			if tt.expectList {
				// the customer and the call filters always come from the identity and the verified call
				filters := map[interpret.Field]any{
					interpret.FieldCustomerID: saiCustomerID,
					interpret.FieldCallID:     saiCallID,
					interpret.FieldDeleted:    false,
				}
				mockReq.EXPECT().InterpretV1InterpretList(ctx, saiToken, uint64(10), filters).Return([]interpret.Interpret{
					{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, CallID: saiCallID, Direction: interpret.DirectionIn},
				}, nil)
			}

			res, err := h.ServiceAgentInterpretList(ctx, tt.agent, tt.callID, 10, saiToken)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectList && (len(res) != 1 || res[0].Direction != interpret.DirectionIn) {
				t.Errorf("Wrong result. got: %v", res)
			}
		})
	}

	t.Run("list error is returned", func(t *testing.T) {
		h, mockReq := saiNewHandler(t)
		ctx := context.Background()

		mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(saiCall(nil), nil)
		mockReq.EXPECT().InterpretV1InterpretList(ctx, saiToken, uint64(10), gomock.Any()).Return(nil, errRPC)

		if _, err := h.ServiceAgentInterpretList(ctx, saiAgent(amagent.PermissionCustomerAgent), saiCallID, 10, saiToken); !errors.Is(err, errRPC) {
			t.Errorf("Wrong match. expect: %v, got: %v", errRPC, err)
		}
	})
}

// Test_InterpretCreate_directionCheck: the admin and manager start also fails closed against an old interpret-manager.
func Test_InterpretCreate_directionCheck(t *testing.T) {
	tests := []struct {
		name string

		opts       interpret.Options
		created    *interpret.Interpret
		expectStop bool
		expectErr  error
	}{
		{"omitted direction, empty answer", interpret.Options{Language: "en-US"}, &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID}}, false, nil},
		{"both, answered both", interpret.Options{Language: "en-US", Direction: interpret.DirectionBoth}, &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID}, Direction: interpret.DirectionBoth}, false, nil},
		{"in, answered empty (old pod)", interpret.Options{Language: "en-US", Direction: interpret.DirectionIn}, &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID}}, true, serviceerrors.ErrServiceUnavailable},
		{"both, answered out (old pod)", interpret.Options{Language: "en-US", Direction: interpret.DirectionBoth}, &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID}, Direction: interpret.DirectionOut}, true, serviceerrors.ErrServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, mockReq := saiNewHandler(t)
			ctx := context.Background()

			mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(&cmcall.Call{Identity: commonidentity.Identity{ID: saiCallID, CustomerID: saiCustomerID}}, nil)
			mockReq.EXPECT().InterpretV1InterpretCreate(ctx, saiCustomerID, uuid.Nil, saiCallID, tt.opts).Return(tt.created, nil)
			if tt.expectStop {
				mockReq.EXPECT().InterpretV1InterpretStop(ctx, saiInterpretID).Return(tt.created, nil)
			}

			res, err := h.InterpretCreate(ctx, saiAgent(amagent.PermissionCustomerAdmin), saiCallID, tt.opts)
			if !errors.Is(err, tt.expectErr) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if tt.expectErr != nil && res != nil {
				t.Errorf("An error must not return a result. got: %v", res)
			}
		})
	}
}

// Test_InterpretAdminEndpoints_stillDenyAgent is the regression test of the admin and manager endpoints:
// a plain agent, even on its own leg, is still rejected by every one of them.
func Test_InterpretAdminEndpoints_stillDenyAgent(t *testing.T) {
	h, mockReq := saiNewHandler(t)
	ctx := context.Background()
	agent := saiAgent(amagent.PermissionCustomerAgent)

	own := saiCall(nil)
	row := &interpret.Interpret{Identity: commonidentity.Identity{ID: saiInterpretID, CustomerID: saiCustomerID}, CallID: saiCallID}

	mockReq.EXPECT().CallV1CallGet(ctx, saiCallID).Return(own, nil)
	mockReq.EXPECT().InterpretV1InterpretGet(ctx, saiInterpretID).Return(row, nil).Times(4)

	if _, err := h.InterpretCreate(ctx, agent, saiCallID, interpret.Options{}); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Create. expect: ErrPermissionDenied, got: %v", err)
	}
	if _, err := h.InterpretGet(ctx, agent, saiInterpretID); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Get. expect: ErrPermissionDenied, got: %v", err)
	}
	if _, err := h.InterpretList(ctx, agent, 10, saiToken); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("List. expect: ErrPermissionDenied, got: %v", err)
	}
	if _, err := h.InterpretStop(ctx, agent, saiInterpretID); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Stop. expect: ErrPermissionDenied, got: %v", err)
	}
	if _, err := h.InterpretDelete(ctx, agent, saiInterpretID); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Delete. expect: ErrPermissionDenied, got: %v", err)
	}
	if _, err := h.InterpretUtteranceList(ctx, agent, saiInterpretID, 10, saiToken); !errors.Is(err, serviceerrors.ErrPermissionDenied) {
		t.Errorf("Utterances. expect: ErrPermissionDenied, got: %v", err)
	}
}
