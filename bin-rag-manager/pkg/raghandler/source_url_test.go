package raghandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-rag-manager/models/rag"
	"monorepo/bin-rag-manager/pkg/dbhandler"
)

func Test_validateSourceURLs(t *testing.T) {
	tests := []struct {
		name string
		urls []string

		expectErr bool
	}{
		{name: "none"},
		{name: "public", urls: []string{"https://docs.example.com/a", "http://8.8.8.8/b"}},
		{name: "one internal address among them", urls: []string{"https://docs.example.com/a", "http://10.0.0.1/b"}, expectErr: true},
		{name: "another scheme", urls: []string{"ftp://example.com/a"}, expectErr: true},
		{name: "decimal address", urls: []string{"http://2130706433/"}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSourceURLs(tt.urls)
			if !tt.expectErr {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}

			var ve *cerrors.VoipbinError
			if !stderrors.As(err, &ve) || ve.Reason != "INVALID_SOURCE_URL" || ve.Status != cerrors.StatusInvalidArgument {
				t.Errorf("Wrong match. expect: INVALID_SOURCE_URL, got: %v", err)
			}
		})
	}
}

// Test_RagCreate_invalidSourceURL checks that nothing is stored when one source URL is refused.
func Test_RagCreate_invalidSourceURL(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &ragHandler{dbHandler: dbhandler.NewMockDBHandler(mc)}

	res, err := h.RagCreate(context.Background(), uuid.Nil, "name", "", nil, []string{"https://docs.example.com/a", "http://127.0.0.1/b"})
	if res != nil || err == nil {
		t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
	}
}

func Test_RagAddSources_invalidSourceURL(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &ragHandler{dbHandler: mockDB}

	id := uuid.FromStringOrNil("0d0f4a1e-2b39-4d1a-9f54-3a2a5f0c9b11")
	mockDB.EXPECT().RagGet(gomock.Any(), id).Return(&rag.Rag{ID: id}, nil)

	res, err := h.RagAddSources(context.Background(), id, nil, []string{"file:///etc/passwd"})
	if res != nil || err == nil {
		t.Errorf("Wrong match. expect: error, got: %v", fmt.Sprint(res, err))
	}
}
