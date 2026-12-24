package keyhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/secretcrypto"

	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

func Test_Check(t *testing.T) {
	crypto, errCrypto := secretcrypto.New("1:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if errCrypto != nil {
		t.Fatalf("could not create the crypto. err: %v", errCrypto)
	}
	other, errOther := secretcrypto.New("1:ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA=")
	if errOther != nil {
		t.Fatalf("could not create the crypto. err: %v", errOther)
	}

	// a stored key as Rotate writes it
	mc := gomock.NewController(t)
	db := dbhandler.NewMockDBHandler(mc)
	h := NewKeyHandler(db, crypto)

	var stored *signin.Key
	db.EXPECT().PoppyKeyList(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	db.EXPECT().PoppyKeyCleanup(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	db.EXPECT().PoppyKeyCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, k *signin.Key) error {
		stored = k
		return nil
	})
	errEnsure := h.Ensure(context.Background(), uuid.Must(uuid.NewV4()))
	if stored == nil {
		t.Fatalf("no key was stored. err: %v", errEnsure)
	}

	tests := []struct {
		name   string
		crypto *secretcrypto.Crypto
		keys   []*signin.Key
		errDB  error

		expectChecked int
		expectFailed  int
		expectErr     bool
	}{
		{"all usable", crypto, []*signin.Key{stored, stored}, nil, 2, 0, false},
		{"no keys", crypto, nil, nil, 0, 0, false},
		{"wrong encryption key", other, []*signin.Key{stored}, nil, 1, 1, false},
		{"broken ciphertext", crypto, []*signin.Key{{PrivateKeyCiphertext: []byte("broken"), EncryptionKeyVersion: 1}}, nil, 1, 1, false},
		{"table not readable", crypto, nil, errors.New("no such table"), 0, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			db := dbhandler.NewMockDBHandler(mc)
			db.EXPECT().PoppyKeyListAll(gomock.Any()).Return(tt.keys, tt.errDB)

			checked, failed, err := NewKeyHandler(db, tt.crypto).Check(context.Background())
			if (err != nil) != tt.expectErr || checked != tt.expectChecked || failed != tt.expectFailed {
				t.Errorf("Wrong match. expect: %d, %d, err %v, got: %d, %d, %v", tt.expectChecked, tt.expectFailed, tt.expectErr, checked, failed, err)
			}
		})
	}
}
