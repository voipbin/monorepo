package dbhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-common-handler/models/identity"
)

func Test_McpServer_requireVerifiedVisitor(t *testing.T) {
	db := newPrivateDB(t)
	h, _, mockCache := newCov90Handler(t, db)
	_ = mockCache
	ctx := context.Background()

	for _, value := range []bool{true, false} {
		id := uuid.Must(uuid.NewV4())
		if err := h.McpServerCreate(ctx, &mcpserver.McpServer{Identity: identity.Identity{ID: id, CustomerID: cov90Other}, RequireVerifiedVisitor: value}); err != nil {
			t.Fatalf("create: %v", err)
		}
		res, err := h.mcpserverGetFromDB(ctx, id)
		if err != nil || res.RequireVerifiedVisitor != value {
			t.Fatalf("get: %v, %v", res, err)
		}
		if err := h.McpServerUpdate(ctx, id, map[mcpserver.Field]any{mcpserver.FieldRequireVerifiedVisitor: !value}); err != nil {
			t.Fatalf("update: %v", err)
		}
		if res, err = h.mcpserverGetFromDB(ctx, id); err != nil || res.RequireVerifiedVisitor == value {
			t.Fatalf("get after update: %v, %v", res, err)
		}
	}
}
