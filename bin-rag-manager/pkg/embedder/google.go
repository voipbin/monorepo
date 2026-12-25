package embedder

import (
	"context"
	"fmt"
	"math"

	"google.golang.org/genai"
)

// Dimension is the length of every vector, fixed by the vector column type.
const Dimension = 768

const (
	taskTypeDocument = "RETRIEVAL_DOCUMENT"
	taskTypeQuery    = "RETRIEVAL_QUERY"
)

// Embedder defines the interface for text embedding
type Embedder interface {
	EmbedTexts(ctx context.Context, texts []string) ([][]float32, error)
	EmbedText(ctx context.Context, text string) ([]float32, error)
	// Model returns the name of the model that produces the vectors.
	Model() string
}

// googleEmbedder implements Embedder using Google's Gemini embedding API
type googleEmbedder struct {
	client *genai.Client
	model  string
}

// NewGoogleEmbedder creates a new Google Vertex AI embedder.
// Authentication uses Application Default Credentials.
func NewGoogleEmbedder(ctx context.Context, project, location, model string) (Embedder, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  project,
		Location: location,
	})
	if err != nil {
		return nil, fmt.Errorf("could not create genai client: %w", err)
	}

	return &googleEmbedder{
		client: client,
		model:  model,
	}, nil
}

// Model returns the embedding model name
func (e *googleEmbedder) Model() string {
	return e.model
}

// EmbedTexts embeds multiple texts and returns their embedding vectors
func (e *googleEmbedder) EmbedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	allEmbeddings := make([][]float32, 0, len(texts))

	for _, text := range texts {
		values, err := e.embed(ctx, text, taskTypeDocument)
		if err != nil {
			return nil, err
		}
		allEmbeddings = append(allEmbeddings, values)
	}

	return allEmbeddings, nil
}

// EmbedText embeds a single text and returns its embedding vector
func (e *googleEmbedder) EmbedText(ctx context.Context, text string) ([]float32, error) {
	return e.embed(ctx, text, taskTypeQuery)
}

func (e *googleEmbedder) embed(ctx context.Context, text, taskType string) ([]float32, error) {
	dimension := int32(Dimension)

	result, err := e.client.Models.EmbedContent(
		ctx,
		e.model,
		genai.Text(text),
		&genai.EmbedContentConfig{
			TaskType:             taskType,
			OutputDimensionality: &dimension,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("could not create embedding: %w", &callError{cause: err})
	}

	if len(result.Embeddings) == 0 || result.Embeddings[0] == nil {
		return nil, fmt.Errorf("%w: no embedding returned", ErrUnusableResponse)
	}

	values := result.Embeddings[0].Values
	if err := checkVector(values); err != nil {
		return nil, err
	}

	return values, nil
}

// checkVector rejects vectors that cannot be stored or give no cosine distance.
func checkVector(values []float32) error {
	if len(values) != Dimension {
		return fmt.Errorf("%w: expected %d dimensions, got %d", ErrUnusableResponse, Dimension, len(values))
	}

	nonZero := false
	for _, v := range values {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("%w: non-finite value", ErrUnusableResponse)
		}
		if v != 0 {
			nonZero = true
		}
	}
	if !nonZero {
		return fmt.Errorf("%w: zero vector", ErrUnusableResponse)
	}

	return nil
}
