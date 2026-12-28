package pushringhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"

	pmnotification "monorepo/bin-push-manager/models/notification"
)

// The connect has to be judged again when every push failed while SIP legs continue: the legs may have ended already.
func Test_SetPushFailed(t *testing.T) {
	for name, contacts := range map[string]bool{"SIP legs continue": true, "no SIP contact": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			if !contacts {
				e.contacts = nil
			}
			e.sendResult = func(pmnotification.Kind, uuid.UUID) (*pmnotification.SendResult, error) {
				return &pmnotification.SendResult{DeviceCount: 1, SentCount: 0}, nil
			}
			told := []uuid.UUID{}
			e.h.SetPushFailed(func(_ context.Context, flowID uuid.UUID) { told = append(told, flowID) })

			s := e.session(e.start().SessionID)

			switch {
			case contacts && (len(told) != 1 || told[0] != s.FlowID):
				t.Errorf("Wrong match. expect: [%s], got: %v", s.FlowID, told)
			case !contacts && len(told) != 0:
				t.Errorf("Wrong match. expect: nothing, got: %v", told)
			}
		})
	}
}
