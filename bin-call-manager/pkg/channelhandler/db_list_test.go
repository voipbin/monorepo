package channelhandler

import (
	"context"
	"fmt"
	"testing"

	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_List(t *testing.T) {
	filters := map[channel.Field]any{channel.FieldType: channel.TypeJoin}

	tests := []struct {
		name      string
		resp      []*channel.Channel
		respErr   error
		expectErr bool
	}{
		{name: "normal", resp: []*channel.Channel{{ID: "c1"}}},
		{name: "error", respErr: fmt.Errorf("db err"), expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			h := &channelHandler{db: mockDB}
			ctx := context.Background()

			mockDB.EXPECT().ChannelList(ctx, uint64(2), "", filters).Return(tt.resp, tt.respErr)

			res, err := h.List(ctx, 2, "", filters)
			if (err != nil) != tt.expectErr {
				t.Fatalf("unexpected error state: %v", err)
			}
			if !tt.expectErr && len(res) != 1 {
				t.Errorf("wrong result: %v", res)
			}
		})
	}
}
