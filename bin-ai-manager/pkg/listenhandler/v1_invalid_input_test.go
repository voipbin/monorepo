package listenhandler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/ai"
	"monorepo/bin-ai-manager/models/team"
	"monorepo/bin-ai-manager/pkg/aihandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-ai-manager/pkg/teamhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	dmdirect "monorepo/bin-direct-manager/models/direct"
)

const (
	invalidInputCustomerID = "5e4a0680-804e-11ec-8477-2fea5968d85b"
	invalidInputMemberID   = "d4e5f6a7-b8c9-0123-defa-456789012345"
	invalidInputMemberID2  = "e5f6a7b8-c9d0-1234-efab-567890123456"
	invalidInputAIID       = "a092c5d9-632c-48d7-b70b-499f2ca084b1"
	invalidInputTargetID   = "c3d4e5f6-a7b8-9012-cdef-345678901234"
)

// assertInvalidInputResponse checks the status of the response and, for a typed error, its reason
// and that the message holds every wanted part.
func assertInvalidInputResponse(t *testing.T, res *sock.Response, status int, reason string, messageParts []string) {
	t.Helper()

	if res.StatusCode != status {
		t.Fatalf("wrong status. expect: %d, got: %d, data: %s", status, res.StatusCode, res.Data)
	}
	if reason == "" {
		return
	}

	ve := cerrors.FromResponse(res)
	if ve == nil {
		t.Fatalf("expected a typed error. data_type: %s, data: %s", res.DataType, res.Data)
	}
	if ve.Reason != reason {
		t.Errorf("wrong reason. expect: %s, got: %s", reason, ve.Reason)
	}
	for _, part := range messageParts {
		if !strings.Contains(ve.Message, part) {
			t.Errorf("wrong message. expect to contain: %q, got: %q", part, ve.Message)
		}
	}
}

func invalidInputMember(id string, name string, aiID string, transitions string) string {
	if transitions == "" {
		return fmt.Sprintf(`{"id":%q,"name":%q,"ai_id":%q}`, id, name, aiID)
	}
	return fmt.Sprintf(`{"id":%q,"name":%q,"ai_id":%q,"transitions":[%s]}`, id, name, aiID, transitions)
}

func Test_teams_invalidInput(t *testing.T) {
	nilID := uuid.Nil.String()
	member := invalidInputMember(invalidInputMemberID, "sales", invalidInputAIID, "")
	transition := func(name string, next string) string {
		return fmt.Sprintf(`{"function_name":%q,"next_member_id":%q}`, name, next)
	}
	withTransitions := func(transitions ...string) string {
		return invalidInputMember(invalidInputMemberID, "sales", invalidInputAIID, strings.Join(transitions, ","))
	}

	normalAI := &ai.AI{
		Identity: identity.Identity{
			ID:         uuid.FromStringOrNil(invalidInputAIID),
			CustomerID: uuid.FromStringOrNil(invalidInputCustomerID),
		},
		Type: ai.TypeNormal,
	}
	insightAI := &ai.AI{Identity: normalAI.Identity, Type: ai.TypeInsight}
	otherAI := &ai.AI{
		Identity: identity.Identity{ID: normalAI.ID, CustomerID: uuid.FromStringOrNil(invalidInputTargetID)},
		Type:     ai.TypeInsight,
	}

	tests := []struct {
		name string

		startMemberID string
		members       string

		setup func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler)

		expectStatus  int
		expectReason  string
		expectMessage []string
	}{
		{
			name: "members empty", startMemberID: invalidInputMemberID, members: "",
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TEAM_MEMBERS", expectMessage: []string{"members"},
		},
		{
			name: "start member id missing or malformed", startMemberID: nilID, members: member,
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_START_MEMBER_ID", expectMessage: []string{"start_member_id", "valid UUID"},
		},
		{
			name: "start member id of no member", startMemberID: invalidInputMemberID2, members: member,
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_START_MEMBER_ID", expectMessage: []string{invalidInputMemberID2, "does not match"},
		},
		{
			name: "member id missing or malformed", startMemberID: invalidInputMemberID,
			members:      member + "," + invalidInputMember(nilID, "support", invalidInputAIID, ""),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TEAM_MEMBER_ID", expectMessage: []string{"members[1].id", "valid UUID"},
		},
		{
			name: "duplicate member id", startMemberID: invalidInputMemberID, members: member + "," + member,
			expectStatus: http.StatusBadRequest, expectReason: "DUPLICATE_TEAM_MEMBER_ID", expectMessage: []string{invalidInputMemberID},
		},
		{
			name: "member name empty", startMemberID: invalidInputMemberID,
			members:      invalidInputMember(invalidInputMemberID, "", invalidInputAIID, ""),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TEAM_MEMBER_NAME", expectMessage: []string{"name", invalidInputMemberID},
		},
		{
			name: "member ai id missing or malformed", startMemberID: invalidInputMemberID,
			members:      invalidInputMember(invalidInputMemberID, "sales", nilID, ""),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TEAM_MEMBER_AI_ID", expectMessage: []string{"ai_id", invalidInputMemberID, "valid UUID"},
		},
		{
			name: "function name empty", startMemberID: invalidInputMemberID,
			members:      withTransitions(transition("", invalidInputMemberID)),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TRANSITION_FUNCTION_NAME", expectMessage: []string{"function_name", "empty", invalidInputMemberID},
		},
		{
			name: "function name reserved", startMemberID: invalidInputMemberID,
			members:      withTransitions(transition("connect_call", invalidInputMemberID)),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TRANSITION_FUNCTION_NAME", expectMessage: []string{`"connect_call"`, "reserved", invalidInputMemberID},
		},
		{
			name: "function name used twice", startMemberID: invalidInputMemberID,
			members:      withTransitions(transition("to_sales", invalidInputMemberID), transition("to_sales", invalidInputMemberID)),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_TRANSITION_FUNCTION_NAME", expectMessage: []string{`"to_sales"`, "duplicate", invalidInputMemberID},
		},
		{
			name: "next member id missing or malformed", startMemberID: invalidInputMemberID,
			members:      withTransitions(transition("to_sales", nilID)),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_NEXT_MEMBER_ID", expectMessage: []string{"next_member_id", `"to_sales"`, invalidInputMemberID, "valid UUID"},
		},
		{
			name: "next member id of no member", startMemberID: invalidInputMemberID,
			members:      withTransitions(transition("to_sales", invalidInputMemberID2)),
			expectStatus: http.StatusBadRequest, expectReason: "INVALID_NEXT_MEMBER_ID", expectMessage: []string{"next_member_id", `"to_sales"`, invalidInputMemberID},
		},
		{
			name: "insight ai member", startMemberID: invalidInputMemberID, members: member,
			setup: func(_ *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				db.EXPECT().AIGet(gomock.Any(), normalAI.ID).Return(insightAI, nil)
			},
			expectStatus: http.StatusBadRequest, expectReason: "INSIGHT_AI_NOT_ALLOWED", expectMessage: []string{invalidInputMemberID, invalidInputAIID, "insight"},
		},
		{
			name: "member ai of another customer stays not found", startMemberID: invalidInputMemberID, members: member,
			setup: func(_ *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				db.EXPECT().AIGet(gomock.Any(), normalAI.ID).Return(otherAI, nil)
			},
			expectStatus: http.StatusNotFound,
		},
		{
			name: "member ai missing stays not found", startMemberID: invalidInputMemberID, members: member,
			setup: func(_ *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				db.EXPECT().AIGet(gomock.Any(), normalAI.ID).Return(nil, dbhandler.ErrNotFound)
			},
			expectStatus: http.StatusNotFound,
		},
		{
			name: "member ai read failure stays internal", startMemberID: invalidInputMemberID, members: member,
			setup: func(_ *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				db.EXPECT().AIGet(gomock.Any(), normalAI.ID).Return(nil, fmt.Errorf("database down"))
			},
			expectStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		for _, method := range []string{"POST", "PUT"} {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				req := requesthandler.NewMockRequestHandler(mc)
				db := dbhandler.NewMockDBHandler(mc)
				h := &listenHandler{teamHandler: teamhandler.NewTeamHandler(req, nil, db)}
				if tt.setup != nil {
					tt.setup(req, db)
				}

				body := fmt.Sprintf(`{"customer_id":%q,"name":"team","start_member_id":%q,"members":[%s]}`, invalidInputCustomerID, tt.startMemberID, tt.members)

				var res *sock.Response
				var err error
				if method == "POST" {
					res, err = h.processV1TeamsPost(t.Context(), &sock.Request{URI: "/v1/teams", Data: []byte(body)})
				} else {
					id := uuid.FromStringOrNil(invalidInputTargetID)
					db.EXPECT().TeamGet(gomock.Any(), id).Return(&team.Team{
						Identity: identity.Identity{ID: id, CustomerID: uuid.FromStringOrNil(invalidInputCustomerID)},
					}, nil)
					res, err = h.processV1TeamsIDPut(t.Context(), &sock.Request{URI: "/v1/teams/" + invalidInputTargetID, Data: []byte(body)})
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				assertInvalidInputResponse(t, res, tt.expectStatus, tt.expectReason, tt.expectMessage)
			})
		}
	}
}

func Test_teamsPost_internalFailureStaysInternal(t *testing.T) {
	aiID := uuid.FromStringOrNil(invalidInputAIID)
	normalAI := &ai.AI{
		Identity: identity.Identity{ID: aiID, CustomerID: uuid.FromStringOrNil(invalidInputCustomerID)},
		Type:     ai.TypeNormal,
	}

	tests := []struct {
		name  string
		setup func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler)
	}{
		{
			name: "direct hash create fails",
			setup: func(req *requesthandler.MockRequestHandler, _ *dbhandler.MockDBHandler) {
				req.EXPECT().DirectV1DirectCreate(gomock.Any(), normalAI.CustomerID, dmdirect.ResourceTypeAITeam, gomock.Any()).Return(nil, fmt.Errorf("rpc timeout"))
			},
		},
		{
			name: "team insert fails",
			setup: func(req *requesthandler.MockRequestHandler, db *dbhandler.MockDBHandler) {
				req.EXPECT().DirectV1DirectCreate(gomock.Any(), normalAI.CustomerID, dmdirect.ResourceTypeAITeam, gomock.Any()).Return(&dmdirect.Direct{}, nil)
				db.EXPECT().TeamCreate(gomock.Any(), gomock.Any()).Return(fmt.Errorf("database down"))
				req.EXPECT().DirectV1DirectDelete(gomock.Any(), gomock.Any()).Return(&dmdirect.Direct{}, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			req := requesthandler.NewMockRequestHandler(mc)
			db := dbhandler.NewMockDBHandler(mc)
			h := &listenHandler{teamHandler: teamhandler.NewTeamHandler(req, nil, db)}
			db.EXPECT().AIGet(gomock.Any(), aiID).Return(normalAI, nil)
			tt.setup(req, db)

			body := fmt.Sprintf(`{"customer_id":%q,"name":"team","start_member_id":%q,"members":[%s]}`,
				invalidInputCustomerID, invalidInputMemberID, invalidInputMember(invalidInputMemberID, "sales", invalidInputAIID, ""))
			res, err := h.processV1TeamsPost(t.Context(), &sock.Request{URI: "/v1/teams", Data: []byte(body)})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			assertInvalidInputResponse(t, res, http.StatusInternalServerError, "", nil)
		})
	}
}

func Test_ais_invalidInput(t *testing.T) {
	aiID := uuid.FromStringOrNil(invalidInputTargetID)
	storedAI := &ai.AI{
		Identity:    identity.Identity{ID: aiID, CustomerID: uuid.FromStringOrNil(invalidInputCustomerID)},
		Type:        ai.TypeNormal,
		EngineModel: ai.EngineModelOpenaiGPT5,
	}

	tests := []struct {
		name string

		field string
		value string

		// putReadsAI is set for the checks that Update runs after it read the stored AI.
		putReadsAI bool

		expectReason  string
		expectMessage []string
	}{
		{
			name: "invalid type", field: "type", value: "bogus", putReadsAI: true,
			expectReason: "INVALID_AI_TYPE", expectMessage: []string{"invalid type: bogus", "valid values", "insight", "normal"},
		},
		{
			name: "invalid tts_type", field: "tts_type", value: "bogus",
			expectReason: "INVALID_TTS_TYPE", expectMessage: []string{"invalid tts_type: bogus", "valid values", "elevenlabs"},
		},
		{
			name: "invalid stt_type", field: "stt_type", value: "bogus",
			expectReason: "INVALID_STT_TYPE", expectMessage: []string{"invalid stt_type: bogus", "valid values", "deepgram"},
		},
	}

	for _, tt := range tests {
		for _, method := range []string{"POST", "PUT"} {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				mc := gomock.NewController(t)
				db := dbhandler.NewMockDBHandler(mc)
				h := &listenHandler{aiHandler: aihandler.NewAIHandler(requesthandler.NewMockRequestHandler(mc), nil, db, nil)}

				body, errMarshal := json.Marshal(map[string]any{
					"customer_id":  invalidInputCustomerID,
					"engine_model": ai.EngineModelOpenaiGPT5,
					tt.field:       tt.value,
				})
				if errMarshal != nil {
					t.Fatalf("could not marshal the request: %v", errMarshal)
				}

				var res *sock.Response
				var err error
				if method == "POST" {
					res, err = h.processV1AIsPost(t.Context(), &sock.Request{URI: "/v1/ais", Data: body})
				} else {
					if tt.putReadsAI {
						db.EXPECT().AIGet(gomock.Any(), aiID).Return(storedAI, nil)
					}
					res, err = h.processV1AIsIDPut(t.Context(), &sock.Request{URI: "/v1/ais/" + invalidInputTargetID, Data: body})
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				assertInvalidInputResponse(t, res, http.StatusBadRequest, tt.expectReason, tt.expectMessage)
			})
		}
	}
}

func Test_ais_internalFailureStaysInternal(t *testing.T) {
	aiID := uuid.FromStringOrNil(invalidInputTargetID)
	body := []byte(fmt.Sprintf(`{"customer_id":%q,"engine_model":%q}`, invalidInputCustomerID, ai.EngineModelOpenaiGPT5))

	mc := gomock.NewController(t)
	req := requesthandler.NewMockRequestHandler(mc)
	db := dbhandler.NewMockDBHandler(mc)
	h := &listenHandler{aiHandler: aihandler.NewAIHandler(req, nil, db, nil)}

	req.EXPECT().DirectV1DirectCreate(gomock.Any(), gomock.Any(), dmdirect.ResourceTypeAI, gomock.Any()).Return(nil, fmt.Errorf("rpc timeout"))
	res, err := h.processV1AIsPost(t.Context(), &sock.Request{URI: "/v1/ais", Data: body})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertInvalidInputResponse(t, res, http.StatusInternalServerError, "", nil)

	db.EXPECT().AIGet(gomock.Any(), aiID).Return(nil, fmt.Errorf("database down"))
	res, err = h.processV1AIsIDPut(t.Context(), &sock.Request{URI: "/v1/ais/" + invalidInputTargetID, Data: body})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertInvalidInputResponse(t, res, http.StatusInternalServerError, "", nil)
}
