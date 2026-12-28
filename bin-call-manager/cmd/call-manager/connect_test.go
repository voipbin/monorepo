package main

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

func Test_wireConnectHandler(t *testing.T) {
	mc := gomock.NewController(t)
	connectH := connecthandler.NewMockConnectHandler(mc)
	callH := callhandler.NewMockCallHandler(mc)
	groupcallH := groupcallhandler.NewMockGroupcallHandler(mc)
	pushH := pushringhandler.NewMockPushRingHandler(mc)

	var told pushringhandler.PushFailedFunc
	callH.EXPECT().SetConnectHandler(connectH)
	groupcallH.EXPECT().SetConnectHandler(connectH)
	pushH.EXPECT().SetPushFailed(gomock.Any()).Do(func(f pushringhandler.PushFailedFunc) { told = f })
	wireConnectHandler(connectH, callH, groupcallH, pushH)

	flowID := uuid.Must(uuid.NewV4())
	connectH.EXPECT().LegEnded(context.Background(), flowID)
	told(context.Background(), flowID)
}
