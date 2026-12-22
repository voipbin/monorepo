package variablehandler

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// a substituted value of a sign-in can reach a log under another key.
func Test_Substitute_masksPoppyValuesInLogs(t *testing.T) {
	logredact.Reset()
	defer logredact.Reset()

	mc := gomock.NewController(t)
	defer mc.Finish()
	mockDB := dbhandler.NewMockDBHandler(mc)
	h := &variableHandler{db: mockDB}
	id := uuid.FromStringOrNil("7e5116e2-f477-11ec-9c08-b343a05abaee")
	mockDB.EXPECT().VariableGet(gomock.Any(), id).Return(&variable.Variable{ID: id, Variables: map[string]string{
		"voipbin.poppy.phone_number": "+15550000001",
		"voipbin.poppy.history":      `[{"role":"user","text":"my order"}]`,
	}}, nil)

	res, err := h.Substitute(context.Background(), id, "to ${voipbin.poppy.phone_number}, past ${voipbin.poppy.history}")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	buf := &bytes.Buffer{}
	logger := logrus.New()
	logger.SetOutput(buf)
	logger.SetFormatter(&logrus.JSONFormatter{})
	logger.AddHook(logredact.New())
	logger.WithField("text", res).Info("substituted: " + res)

	for _, secret := range []string{"+15550000001", "my order"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("Wrong match. %s is in the log: %s", secret, buf.String())
		}
	}
}
