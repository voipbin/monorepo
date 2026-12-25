package raghandler

import "github.com/prometheus/client_golang/prometheus"

const metricsNamespace = "bin_rag_manager"

const (
	reembedResultEmbedded = "embedded"
	reembedResultFailed   = "failed"
)

var (
	promQueryEmbeddingProcessTime = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "query_embedding_process_time",
			Help:      "Time to embed a query, in milliseconds",
			Buckets:   []float64{50, 100, 200, 300, 500, 1000, 3000, 5000, 10000},
		},
	)

	promReembedChunkTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "reembed_chunk_total",
			Help:      "Chunks handled by the re-embed worker",
		},
		[]string{"result"},
	)
)

func init() {
	prometheus.MustRegister(promQueryEmbeddingProcessTime, promReembedChunkTotal)
}
