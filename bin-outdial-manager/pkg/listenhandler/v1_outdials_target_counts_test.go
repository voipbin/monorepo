package listenhandler

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-outdial-manager/models/outdial"
	"monorepo/bin-outdial-manager/pkg/outdialtargethandler"
)

func Test_v1OutdialsTargetCountsGet(t *testing.T) {
	id := uuid.FromStringOrNil("0b8a3c0e-6c8e-4a53-9a55-3b6d2b0e9f11")
	body := func(ids []uuid.UUID) []byte {
		m, err := json.Marshal(map[string]any{"outdial_ids": ids})
		if err != nil {
			t.Fatalf("could not marshal. err: %v", err)
		}
		return m
	}
	many := func(n int) []uuid.UUID {
		res := []uuid.UUID{}
		for i := 0; i < n; i++ {
			res = append(res, uuid.Must(uuid.NewV4()))
		}
		return res
	}
	hundred := many(100)

	tests := []struct {
		name string
		data []byte

		ids       []uuid.UUID // the handler is called with these
		counts    map[uuid.UUID]*outdial.TargetCounts
		err       error
		expectRes int
	}{
		{"normal", body([]uuid.UUID{id}), []uuid.UUID{id}, map[uuid.UUID]*outdial.TargetCounts{id: {Total: 3, Idle: 1, Progressing: 1, Done: 1}}, nil, 200},
		{"largest page", body(hundred), hundred, map[uuid.UUID]*outdial.TargetCounts{}, nil, 200},
		{"busy", body([]uuid.UUID{id}), []uuid.UUID{id}, nil, cerrors.Unavailable(commonoutline.ServiceNameOutdialManager, "OUTDIAL_TARGET_COUNT_BUSY", "busy"), 503},
		{"no body", nil, nil, nil, nil, 400},
		{"not an id", []byte(`{"outdial_ids":["x"]}`), nil, nil, nil, 400},
		{"no id", body([]uuid.UUID{}), nil, nil, nil, 400},
		{"nil id", body([]uuid.UUID{id, uuid.Nil}), nil, nil, nil, 400},
		{"too many ids", body(many(101)), nil, nil, nil, 400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockTarget := outdialtargethandler.NewMockOutdialTargetHandler(mc)
			h := &listenHandler{outdialTargetHandler: mockTarget}

			if tt.ids != nil {
				mockTarget.EXPECT().CountByOutdialIDs(context.Background(), tt.ids).Return(tt.counts, tt.err)
			}

			res, err := h.processRequest(&sock.Request{
				URI:    "/v1/outdials/target_counts",
				Method: sock.RequestMethodGet,
				Data:   tt.data,
			})
			if err != nil {
				t.Fatalf("expected no error. err: %v", err)
			}
			if res.StatusCode != tt.expectRes {
				t.Fatalf("wrong status. expect: %d, got: %d", tt.expectRes, res.StatusCode)
			}
			if tt.expectRes != 200 {
				return
			}

			got := map[uuid.UUID]*outdial.TargetCounts{}
			if err := json.Unmarshal(res.Data, &got); err != nil {
				t.Fatalf("could not unmarshal. err: %v", err)
			}
			if !reflect.DeepEqual(got, tt.counts) {
				t.Errorf("wrong counts. expect: %v, got: %v", tt.counts, got)
			}
		})
	}
}

// Only a GET counts. Any other method does not reach the handler.
func Test_v1OutdialsTargetCounts_otherMethod(t *testing.T) {
	mc := gomock.NewController(t)
	h := &listenHandler{outdialTargetHandler: outdialtargethandler.NewMockOutdialTargetHandler(mc)}

	res, err := h.processRequest(&sock.Request{
		URI:    "/v1/outdials/target_counts",
		Method: sock.RequestMethodPost,
		Data:   []byte(`{"outdial_ids":["0b8a3c0e-6c8e-4a53-9a55-3b6d2b0e9f11"]}`),
	})
	if err != nil || res.StatusCode != 404 {
		t.Errorf("wrong result. res: %v, err: %v", res, err)
	}
}
