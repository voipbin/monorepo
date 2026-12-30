package activeflowhandler

import (
	amai "monorepo/bin-ai-manager/models/ai"
	amteam "monorepo/bin-ai-manager/models/team"
	cmcall "monorepo/bin-call-manager/models/call"
	cmrecording "monorepo/bin-call-manager/models/recording"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	qmqueue "monorepo/bin-queue-manager/models/queue"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

// expectOwnedReferences lets an action read the resources it names, all owned by the given customer.
// It is for tests of the actions themselves; the ownership check has its own tests.
func expectOwnedReferences(req *requesthandler.MockRequestHandler, customerID uuid.UUID) {
	owned := commonidentity.Identity{CustomerID: customerID}
	anyArg := gomock.Any()

	req.EXPECT().AIV1AIGet(anyArg, anyArg).Return(&amai.AI{Identity: owned}, nil).AnyTimes()
	req.EXPECT().AIV1TeamGet(anyArg, anyArg).Return(&amteam.Team{Identity: owned}, nil).AnyTimes()
	req.EXPECT().CallV1CallGet(anyArg, anyArg).Return(&cmcall.Call{Identity: owned}, nil).AnyTimes()
	req.EXPECT().CallV1RecordingGet(anyArg, anyArg).Return(&cmrecording.Recording{Identity: owned}, nil).AnyTimes()
	req.EXPECT().ConferenceV1ConferenceGet(anyArg, anyArg).Return(&cfconference.Conference{Identity: owned}, nil).AnyTimes()
	req.EXPECT().ConversationV1ConversationGet(anyArg, anyArg).Return(&cvconversation.Conversation{Identity: owned}, nil).AnyTimes()
	req.EXPECT().QueueV1QueueGet(anyArg, anyArg).Return(&qmqueue.Queue{Identity: owned}, nil).AnyTimes()
	req.EXPECT().TranscribeV1TranscribeGet(anyArg, anyArg).Return(&tmtranscribe.Transcribe{Identity: owned}, nil).AnyTimes()
}
