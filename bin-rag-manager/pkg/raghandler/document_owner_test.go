package raghandler

import (
	"context"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	smfile "monorepo/bin-storage-manager/models/file"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-rag-manager/models/document"
)

// Test_documentIngest_fileOfOtherCustomer verifies that a file of another customer is not
// downloaded and that the document ends like the one of a missing file.
func Test_documentIngest_fileOfOtherCustomer(t *testing.T) {
	doc := &document.Document{ID: covDocID, RagID: covRagID, CustomerID: covCustomerID, StorageFileID: covFileID, RetryCount: maxRetryCount}
	notFound := cerrors.NotFound(commonoutline.ServiceNameStorageManager, "FILE_NOT_FOUND", "The file was not found.")

	run := func(t *testing.T, file *smfile.File, fileErr error) (document.Status, string) {
		f := newIngestFixture(t)
		var status document.Status
		var message string
		f.db.EXPECT().DocumentClaimForProcessing(gomock.Any(), covDocID).Return(doc, nil)
		f.req.EXPECT().StorageV1FileGet(gomock.Any(), covFileID).Return(file, fileErr)
		f.db.EXPECT().DocumentUpdate(gomock.Any(), covDocID, gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, fields map[document.Field]any) error {
			status, _ = fields[document.FieldStatus].(document.Status)
			message, _ = fields[document.FieldStatusMessage].(string)
			return nil
		})
		// the strict bucket mock fails the test on any download
		f.h.documentIngest(doc)
		return status, message
	}

	expectStatus, expectMessage := run(t, nil, notFound)

	// larger than the limit: the size of the other customer's file must not show in the message
	other := &smfile.File{Filesize: maxFileSize + 1, BucketName: "b", Filepath: "p", Filename: "a.txt"}
	other.CustomerID = uuid.FromStringOrNil("99999999-9999-9999-9999-999999999999")
	status, message := run(t, other, nil)

	if status != expectStatus || message != expectMessage {
		t.Errorf("Wrong match. expect: %s %q, got: %s %q", expectStatus, expectMessage, status, message)
	}
}
