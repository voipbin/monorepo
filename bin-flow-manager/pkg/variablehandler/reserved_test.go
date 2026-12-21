package variablehandler

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
)

var reservedVariantKeys = []string{
	"voipbin.poppy.decision",
	"VOIPBIN.POPPY.decision",
	"VoIPBin.Poppy.x",
	" voipbin.poppy.x",
	"voipbin.poppy.x ",
	"\t voipbin.poppy.x\n",
	"voipbin.poppy.",
}

func Test_IsReservedPoppyKey(t *testing.T) {
	tests := []struct {
		key    string
		expect bool
	}{
		{"voipbin.poppy.decision", true},
		{"VOIPBIN.POPPY.X", true},
		{"  VoIPBin.Poppy.x", true},
		{"voipbin.poppy.", true},
		{"voipbin.poppy", false},
		{"voipbin.poppyx.y", false},
		{"voipbin.conversation.self.name", false},
		{"voipbin.aicall.id", false},
		{"voipbin.call.source.name", false},
		{"voipbin.queue.id", false},
		{"x.voipbin.poppy.y", false},
		{"poppy.voipbin.x", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if res := IsReservedPoppyKey(tt.key); res != tt.expect {
				t.Errorf("Wrong match. key: %q, expect: %v, got: %v", tt.key, tt.expect, res)
			}
		})
	}
}

// Test_SetVariable_reserved checks that nothing is read or written (the database mock has no
// expectation) for a reserved key, also when it is mixed with normal keys. The map is mixed
// repeatedly because the iteration order of a map is random.
func Test_SetVariable_reserved(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322110")

	for _, key := range reservedVariantKeys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}

			if err := h.SetVariable(context.Background(), id, map[string]string{key: "v"}); !errors.Is(err, ErrReservedVariableKey) {
				t.Errorf("Wrong match. expect: ErrReservedVariableKey, got: %v", err)
			}

			for i := 0; i < 50; i++ {
				err := h.SetVariable(context.Background(), id, map[string]string{"a": "1", "b": "2", key: "v", "voipbin.call.x": "3"})
				if !errors.Is(err, ErrReservedVariableKey) {
					t.Fatalf("Wrong match. expect: ErrReservedVariableKey, got: %v", err)
				}
			}
		})
	}
}

func Test_SetVariable_otherSystemKeys(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322111")
	keys := []string{"voipbin.conversation.self.name", "voipbin.aicall.id", "voipbin.call.source.name", "voipbin.queue.id", "voipbin.poppy", "plain"}

	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &variableHandler{db: mockDB}
			ctx := context.Background()

			mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
			mockDB.EXPECT().VariableUpdate(ctx, &variable.Variable{ID: id, Variables: map[string]string{key: "v"}}).Return(nil)

			if err := h.SetVariable(ctx, id, map[string]string{key: "v"}); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_DeleteVariable_reserved(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322112")

	for _, key := range reservedVariantKeys {
		t.Run(key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}

			if err := h.DeleteVariable(context.Background(), id, key); !errors.Is(err, ErrReservedVariableKey) {
				t.Errorf("Wrong match. expect: ErrReservedVariableKey, got: %v", err)
			}
		})
	}
}

func Test_DeleteVariable_otherSystemKey(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322113")

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &variableHandler{db: mockDB}
	ctx := context.Background()

	mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{"voipbin.queue.id": "x"}}, nil)
	mockDB.EXPECT().VariableUpdate(ctx, &variable.Variable{ID: id, Variables: map[string]string{}}).Return(nil)

	if err := h.DeleteVariable(ctx, id, "voipbin.queue.id"); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_SetPoppyVariables(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322114")

	t.Run("canonical keys are stored with the value as it is", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &variableHandler{db: mockDB}
		ctx := context.Background()

		// the existing variable is used for the substitution of the generic write; the trusted write must not.
		mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{"other": "kept", "secret": "s"}}, nil)
		mockDB.EXPECT().VariableUpdate(ctx, &variable.Variable{ID: id, Variables: map[string]string{
			"other":                "kept",
			"secret":               "s",
			"voipbin.poppy.result": "${secret}",
			"voipbin.poppy.scope":  "allow",
		}}).Return(nil)

		err := h.SetPoppyVariables(ctx, id, map[string]string{"voipbin.poppy.result": "${secret}", "voipbin.poppy.scope": "allow"})
		if err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	t.Run("empty map is a no-op", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}
		if err := h.SetPoppyVariables(context.Background(), id, map[string]string{}); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
		if err := h.SetPoppyVariables(context.Background(), id, nil); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	invalid := []string{
		"VoIPBin.Poppy.x",
		" voipbin.poppy.x",
		"voipbin.poppy.",
		"voipbin.poppy",
		"voipbin.conversation.self.name",
		"plain",
		"",
	}
	for _, key := range invalid {
		t.Run("invalid key "+key, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}

			for i := 0; i < 20; i++ {
				err := h.SetPoppyVariables(context.Background(), id, map[string]string{"voipbin.poppy.ok": "1", key: "v"})
				if !errors.Is(err, ErrInvalidPoppyVariableKey) {
					t.Fatalf("Wrong match. expect: ErrInvalidPoppyVariableKey, got: %v", err)
				}
			}
		})
	}
}

// Test_poppyKeySets checks that the generic write and the trusted write never accept the same key.
func Test_poppyKeySets(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322115")
	canonical := "voipbin.poppy.decision"

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &variableHandler{db: mockDB}
	ctx := context.Background()

	// the generic write rejects the canonical key (no database call).
	if err := h.SetVariable(ctx, id, map[string]string{canonical: "v"}); !errors.Is(err, ErrReservedVariableKey) {
		t.Errorf("The generic write must reject the key. got: %v", err)
	}

	// the trusted write accepts it.
	mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
	mockDB.EXPECT().VariableUpdate(ctx, &variable.Variable{ID: id, Variables: map[string]string{canonical: "v"}}).Return(nil)
	if err := h.SetPoppyVariables(ctx, id, map[string]string{canonical: "v"}); err != nil {
		t.Errorf("The trusted write must accept the key. got: %v", err)
	}

	// every spelling variant is rejected by both writes.
	for _, key := range reservedVariantKeys {
		if key == canonical {
			continue
		}
		if err := h.SetVariable(ctx, id, map[string]string{key: "v"}); !errors.Is(err, ErrReservedVariableKey) {
			t.Errorf("The generic write must reject %q. got: %v", key, err)
		}
		if strings.HasPrefix(key, ReservedPrefixPoppy) && len(key) > len(ReservedPrefixPoppy) {
			// the exact prefix with a suffix is a valid trusted key (this variant only differs after the prefix).
			continue
		}
		if err := h.SetPoppyVariables(ctx, id, map[string]string{key: "v"}); !errors.Is(err, ErrInvalidPoppyVariableKey) {
			t.Errorf("The trusted write must reject %q. got: %v", key, err)
		}
	}
}

// Test_reservedKeyError_text checks that a user controlled key is quoted and truncated in the error.
func Test_reservedKeyError_text(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322116")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}
	ctx := context.Background()

	long := "voipbin.poppy." + strings.Repeat("x", 300)
	for name, err := range map[string]error{
		"set":    h.SetVariable(ctx, id, map[string]string{"voipbin.poppy.a\nb": "v"}),
		"delete": h.DeleteVariable(ctx, id, "voipbin.poppy.a\nb"),
	} {
		if err == nil || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), `a\nb`) {
			t.Errorf("Wrong match. %s: the key must be quoted. got: %v", name, err)
		}
	}

	for name, err := range map[string]error{
		"set":    h.SetVariable(ctx, id, map[string]string{long: "v"}),
		"delete": h.DeleteVariable(ctx, id, long),
		"poppy":  h.SetPoppyVariables(ctx, id, map[string]string{"x" + long: "v"}),
	} {
		if err == nil || len(err.Error()) > 200 {
			t.Errorf("Wrong match. %s: the key must be truncated. got length: %v", name, err)
		}
	}
}

// Test_errorKeyLimit checks the exact cut of a user controlled key in an error.
func Test_errorKeyLimit(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322117")

	mc := gomock.NewController(t)
	defer mc.Finish()

	h := &variableHandler{db: dbhandler.NewMockDBHandler(mc)}
	ctx := context.Background()

	long := "voipbin.poppy." + strings.Repeat("x", 300)
	errReserved := h.SetVariable(ctx, id, map[string]string{long: "v"})
	if errReserved == nil || !strings.Contains(errReserved.Error(), `"`+long[:128]+`"`) {
		t.Errorf("Wrong match. the key must be cut at exactly 128 bytes. got: %v", errReserved)
	}

	longInvalid := "x" + long
	errInvalid := h.SetPoppyVariables(ctx, id, map[string]string{longInvalid: "v"})
	if errInvalid == nil || !strings.Contains(errInvalid.Error(), `"`+longInvalid[:128]+`"`) {
		t.Errorf("Wrong match. the key must be cut at exactly 128 bytes. got: %v", errInvalid)
	}

	errQuoted := h.SetPoppyVariables(ctx, id, map[string]string{"a\nb": "v"})
	if errQuoted == nil || strings.Contains(errQuoted.Error(), "\n") {
		t.Errorf("Wrong match. the key must be quoted. got: %v", errQuoted)
	}
}

func Test_SetPoppyVariables_values(t *testing.T) {
	id := uuid.FromStringOrNil("0f1e2d3c-4b5a-4968-8776-655443322118")

	t.Run("suffix case and value spaces are kept", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &variableHandler{db: mockDB}
		ctx := context.Background()

		mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
		mockDB.EXPECT().VariableUpdate(ctx, &variable.Variable{ID: id, Variables: map[string]string{"voipbin.poppy.MixedCase": "  v  "}}).Return(nil)

		if err := h.SetPoppyVariables(ctx, id, map[string]string{"voipbin.poppy.MixedCase": "  v  "}); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
	})

	errDB := errors.New("synthetic database failure")

	t.Run("get error is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &variableHandler{db: mockDB}
		ctx := context.Background()

		mockDB.EXPECT().VariableGet(ctx, id).Return(nil, errDB)

		if err := h.SetPoppyVariables(ctx, id, map[string]string{"voipbin.poppy.x": "v"}); !errors.Is(err, errDB) {
			t.Errorf("Wrong match. expect: %v, got: %v", errDB, err)
		}
	})

	t.Run("update error is returned", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()

		mockDB := dbhandler.NewMockDBHandler(mc)
		h := &variableHandler{db: mockDB}
		ctx := context.Background()

		mockDB.EXPECT().VariableGet(ctx, id).Return(&variable.Variable{ID: id, Variables: map[string]string{}}, nil)
		mockDB.EXPECT().VariableUpdate(ctx, gomock.Any()).Return(errDB)

		if err := h.SetPoppyVariables(ctx, id, map[string]string{"voipbin.poppy.x": "v"}); !errors.Is(err, errDB) {
			t.Errorf("Wrong match. expect: %v, got: %v", errDB, err)
		}
	})
}
