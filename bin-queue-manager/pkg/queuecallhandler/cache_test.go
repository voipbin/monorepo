package queuecallhandler

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-queue-manager/pkg/cachehandler"
)

// testCache returns a cache handler backed by an in-process redis.
func testCache(t *testing.T) cachehandler.CacheHandler {
	mr := miniredis.RunT(t)

	return cachehandler.NewHandler(mr.Addr(), "", 0)
}

// queueCB returns the queue confbridge of the queuecall.
func queueCB(confbridgeID uuid.UUID, queuecallID uuid.UUID) *cmconfbridge.Confbridge {
	return &cmconfbridge.Confbridge{
		Identity:      commonidentity.Identity{ID: confbridgeID},
		ReferenceType: cmconfbridge.ReferenceTypeQueue,
		ReferenceID:   queuecallID,
	}
}
