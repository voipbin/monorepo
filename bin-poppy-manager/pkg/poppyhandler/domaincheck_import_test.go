package poppyhandler

import (
	"context"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

// Test_DomainCheckRunAfterImport: the run after the data copy takes its own selection, not the one of the
// periodic job.
func Test_DomainCheckRunAfterImport(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	db := dbhandler.NewMockDBHandler(mc)
	db.EXPECT().PoppyListDomainCheckAfterImport(gomock.Any(), gomock.Any(), domainCheckBatchSize).Return([]*poppy.Poppy{}, nil)

	h := &poppyHandler{utilHandler: utilhandler.NewUtilHandler(), db: db, issuerBase: "https://poppy.example.com"}
	h.DomainCheckRunAfterImport(context.Background())
}
