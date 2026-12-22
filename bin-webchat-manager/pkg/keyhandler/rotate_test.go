package keyhandler

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/secretcrypto"

	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
)

// Only the keys read before the new one was stored are deleted, so that two calls at the same time
// can not leave a configuration without a key.
func Test_Rotate_revokePrevious_deletesEarlierKeysOnly(t *testing.T) {
	mc := gomock.NewController(t)
	db := dbhandler.NewMockDBHandler(mc)
	crypto, err := secretcrypto.New("1:" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil {
		t.Fatalf("could not make the crypto. err: %v", err)
	}
	h := NewKeyHandler(db, crypto)
	poppyID := uuid.Must(uuid.NewV4())
	earlier := uuid.Must(uuid.NewV4())

	gomock.InOrder(
		db.EXPECT().PoppyKeyList(gomock.Any(), poppyID).Return([]*signin.Key{{ID: earlier}}, nil),
		db.EXPECT().PoppyKeyCreate(gomock.Any(), gomock.Any()).Return(nil),
		db.EXPECT().PoppyKeyDelete(gomock.Any(), []uuid.UUID{earlier}).Return(nil),
	)

	if _, err := h.Rotate(context.Background(), poppyID, true); err != nil {
		t.Errorf("could not rotate. err: %v", err)
	}
}
