package raghandler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-rag-manager/models/query"
)

func (h *ragHandler) QueryRag(ctx context.Context, ragID uuid.UUID, queryText string, topK int) (*query.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "QueryRag",
		"rag_id": ragID,
		"top_k":  topK,
	})

	if topK <= 0 {
		topK = 5
	}

	model := h.embedder.Model()

	// checked first, so a rag that is being converted answers with the same error even when
	// the embedding provider does not work
	if err := h.checkEmbeddingReady(ctx, ragID, model); err != nil {
		log.Infof("Could not search the rag. err: %v", err)
		return nil, err
	}

	// embed the query text
	start := time.Now()
	embedding, err := h.embedder.EmbedText(ctx, queryText)
	elapsed := time.Since(start)
	promQueryEmbeddingProcessTime.Observe(float64(elapsed.Milliseconds()))
	log.Debugf("Embedded the query. duration_ms: %d", elapsed.Milliseconds())
	if err != nil {
		log.Errorf("Could not embed query. err: %v", err)
		return nil, fmt.Errorf("could not embed query: %w", err)
	}

	// vector similarity search
	chunks, scores, err := h.dbHandler.ChunkSearchByRagID(ctx, ragID, model, embedding, topK)
	if err != nil {
		log.Errorf("Could not search chunks. err: %v", err)
		return nil, fmt.Errorf("could not search chunks: %w", err)
	}
	log.Debugf("Found %d matching chunks for rag_id: %s", len(chunks), ragID)

	// checked again: a conversion to another model that started during the search would
	// have left the result partial
	if err := h.checkEmbeddingReady(ctx, ragID, model); err != nil {
		log.Infof("Could not search the rag. err: %v", err)
		return nil, err
	}

	// build sources from chunks + scores
	sources := make([]query.Source, len(chunks))
	for i, c := range chunks {
		// look up document name
		docName := ""
		doc, errDoc := h.dbHandler.DocumentGet(ctx, c.DocumentID)
		if errDoc == nil {
			docName = doc.Name
		}

		sources[i] = query.Source{
			DocumentID:     c.DocumentID,
			DocumentName:   docName,
			SectionTitle:   c.SectionTitle,
			RelevanceScore: scores[i],
			Text:           c.Text,
		}
	}

	return &query.Response{
		Sources: sources,
	}, nil
}

// checkEmbeddingReady returns an error when the rag cannot be searched with vectors of the model.
func (h *ragHandler) checkEmbeddingReady(ctx context.Context, ragID uuid.UUID, model string) error {
	ready, err := h.dbHandler.RagEmbeddingReady(ctx, ragID, model)
	if err != nil {
		return fmt.Errorf("could not check the rag embedding state: %w", err)
	}
	if !ready {
		return cerrors.Unavailable(
			commonoutline.ServiceNameRagManager,
			"RAG_EMBEDDING_IN_PROGRESS",
			"The knowledge base is being re-indexed. Please try again shortly.",
		)
	}

	return nil
}
