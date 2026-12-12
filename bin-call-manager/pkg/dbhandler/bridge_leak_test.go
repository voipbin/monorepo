package dbhandler

import (
	"context"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/testhelper"

	"monorepo/bin-common-handler/pkg/utilhandler"
)

func newBridgeTestHandler(t *testing.T) (*handler, *utilhandler.MockUtilHandler, *cachehandler.MockCacheHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockUtil := utilhandler.NewMockUtilHandler(mc)
	mockCache := cachehandler.NewMockCacheHandler(mc)
	return &handler{utilHandler: mockUtil, db: dbTest, cache: mockCache}, mockUtil, mockCache
}

func Test_BridgeEndIfOpen(t *testing.T) {
	resetTestDB(t)
	h, mockUtil, mockCache := newBridgeTestHandler(t)
	ctx := context.Background()
	id := "b1778000-0001-11f0-8000-000000000001"

	// the row is created
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:00.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	if err := h.BridgeCreate(ctx, &bridge.Bridge{AsteriskID: "ast-1", ID: id, ChannelIDs: []string{}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the first call ends the row
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:01.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	ended, err := h.BridgeEndIfOpen(ctx, id)
	if err != nil || !ended {
		t.Errorf("Wrong match. expect: (true, nil), got: (%v, %v)", ended, err)
	}

	// the second call changes nothing and still refreshes the cache from the database
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:02.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	ended, err = h.BridgeEndIfOpen(ctx, id)
	if err != nil || ended {
		t.Errorf("Wrong match. expect: (false, nil), got: (%v, %v)", ended, err)
	}

	res, err := h.bridgeGetFromDB(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	expectDelete := testhelper.TimePtr("2026-12-13T00:00:01.000000Z")
	if res.TMDelete == nil || !res.TMDelete.Equal(*expectDelete) {
		t.Errorf("Wrong match. the end time was overwritten. expect: %v, got: %v", expectDelete, res.TMDelete)
	}

	// a row that does not exist: nothing ended, no error, nothing to refresh.
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:03.000000Z"))
	ended, err = h.BridgeEndIfOpen(ctx, "b1778000-0001-11f0-8000-00000000ffff")
	if err != nil || ended {
		t.Errorf("Wrong match. expect: (false, nil), got: (%v, %v)", ended, err)
	}
}

func Test_BridgeGetFromDB_bypasses_cache(t *testing.T) {
	resetTestDB(t)
	h, mockUtil, mockCache := newBridgeTestHandler(t)
	ctx := context.Background()
	id := "b1778000-0001-11f0-8000-000000000002"

	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:00.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	if err := h.BridgeCreate(ctx, &bridge.Bridge{AsteriskID: "ast-1", ID: id, ChannelIDs: []string{}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// no cache read is expected (the mock fails on BridgeGet). the cache is refreshed.
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	res, err := h.BridgeGetFromDB(ctx, id)
	if err != nil || res == nil || res.ID != id {
		t.Errorf("Wrong match. got: (%v, %v)", res, err)
	}

	if _, err := h.BridgeGetFromDB(ctx, "b1778000-0001-11f0-8000-00000000ffff"); err != ErrNotFound {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}
}

func Test_BridgeUpdateReported(t *testing.T) {
	resetTestDB(t)
	h, mockUtil, mockCache := newBridgeTestHandler(t)
	ctx := context.Background()
	openID := "b1778000-0001-11f0-8000-000000000003"
	endedID := "b1778000-0001-11f0-8000-000000000004"
	refID := uuid.FromStringOrNil("2e0b5a62-0001-11f0-8000-000000000003")

	// an open row whose channel ids are already filled (a channel entered before the event was handled), and an ended row.
	for _, id := range []string{openID, endedID} {
		mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:00.000000Z"))
		mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
		if err := h.BridgeCreate(ctx, &bridge.Bridge{
			AsteriskID: "ast-1", ID: id, Name: "n", Type: "mixing,video_sfu", ChannelIDs: []string{"ch-1"},
			ReferenceType: bridge.ReferenceTypeCall, ReferenceID: refID,
		}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:01.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	if ended, err := h.BridgeEndIfOpen(ctx, endedID); err != nil || !ended {
		t.Fatalf("Wrong match. expect: (true, nil), got: (%v, %v)", ended, err)
	}

	// open row: the reported fields are overwritten, nothing else is touched.
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	res, err := h.BridgeUpdateReported(ctx, openID, "ast-1", bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "sfu", "src")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	expect := &bridge.Bridge{
		AsteriskID: "ast-1", ID: openID, Name: "n", Type: bridge.TypeMixing, Tech: bridge.TechSoftmix, Class: "stasis", Creator: "Stasis",
		VideoMode: "sfu", VideoSourceID: "src", ChannelIDs: []string{"ch-1"}, ReferenceType: bridge.ReferenceTypeCall, ReferenceID: refID,
		TMCreate: testhelper.TimePtr("2026-12-13T00:00:00.000000Z"),
	}
	if !reflect.DeepEqual(expect, res) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
	}

	// ended row: nothing is written, the ended row is returned (the handler decides from TMDelete).
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	res, err = h.BridgeUpdateReported(ctx, endedID, "ast-1", bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "sfu", "src")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.TMDelete == nil || res.Type != "mixing,video_sfu" || res.Tech != "" || !reflect.DeepEqual(res.ChannelIDs, []string{"ch-1"}) {
		t.Errorf("Wrong match. the ended row was changed: %v", res)
	}

	// missing row
	if _, err := h.BridgeUpdateReported(ctx, "b1778000-0001-11f0-8000-00000000ffff", "ast-1", bridge.TypeMixing, "", "", "", "", ""); err != ErrNotFound {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNotFound, err)
	}
}

// the row of a bridge that Start inserted holds the asterisk id Start was given, which is a routing alias on the
// confbridge path. The BridgeCreated update replaces it with the id the asterisk reports, only while the row is open.
func Test_BridgeUpdateReported_overwrites_asterisk_id(t *testing.T) {
	resetTestDB(t)
	h, mockUtil, mockCache := newBridgeTestHandler(t)
	ctx := context.Background()
	openID := "b1778000-0001-11f0-8000-000000000011"
	endedID := "b1778000-0001-11f0-8000-000000000012"

	for _, id := range []string{openID, endedID} {
		mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:00.000000Z"))
		mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
		if err := h.BridgeCreate(ctx, &bridge.Bridge{AsteriskID: "conference", ID: id, Name: "n", Type: "mixing", ChannelIDs: []string{}}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}
	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:01.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	if _, err := h.BridgeEndIfOpen(ctx, endedID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	res, err := h.BridgeUpdateReported(ctx, openID, "00:11:22:33:44:55", bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.AsteriskID != "00:11:22:33:44:55" {
		t.Errorf("Wrong match. the alias must be replaced by the reported id. got: %q", res.AsteriskID)
	}

	// an ended row is not touched.
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	res, err = h.BridgeUpdateReported(ctx, endedID, "00:11:22:33:44:55", bridge.TypeMixing, bridge.TechSoftmix, "stasis", "Stasis", "", "")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.AsteriskID != "conference" || res.TMDelete == nil {
		t.Errorf("Wrong match. the ended row must stay as it was. got: %v", res)
	}
}

func Test_BridgeCreate_channel_ids_empty_array(t *testing.T) {
	resetTestDB(t)
	h, mockUtil, mockCache := newBridgeTestHandler(t)
	ctx := context.Background()
	id := "b1778000-0001-11f0-8000-000000000005"

	mockUtil.EXPECT().TimeNow().Return(testhelper.TimePtr("2026-12-13T00:00:00.000000Z"))
	mockCache.EXPECT().BridgeSet(gomock.Any(), gomock.Any())
	if err := h.BridgeCreate(ctx, &bridge.Bridge{AsteriskID: "ast-1", ID: id, ChannelIDs: []string{}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the stored value is the JSON array, not SQL NULL (a JSON append on NULL would lose the channel id).
	var raw *string
	if err := dbTest.QueryRow("select channel_ids from call_bridges where id = ?", id).Scan(&raw); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if raw == nil || *raw != "[]" {
		t.Errorf("Wrong match. expect: [], got: %v", raw)
	}
}
