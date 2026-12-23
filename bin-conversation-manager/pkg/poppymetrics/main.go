// Package poppymetrics holds the Prometheus metrics of the Personal Agent Protocol (Poppy)
// conversations. Every label value is one of a fixed list.
package poppymetrics

import (
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-conversation-manager/models/poppy"
)

const namespace = "conversation_manager"

// kinds of a conversation
const (
	kindMain   = "main"
	kindDirect = "direct"
)

var (
	conversationTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_conversation_total", Help: "Created Poppy conversations."},
		[]string{"kind"},
	)
	messageTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Namespace: namespace, Name: "poppy_message_total", Help: "Stored messages of Poppy conversations."},
		[]string{"role", "author"},
	)
)

func init() {
	prometheus.MustRegister(conversationTotal, messageTotal)
}

// ConversationCreated counts a created conversation.
func ConversationCreated(direct bool) {
	kind := kindMain
	if direct {
		kind = kindDirect
	}
	conversationTotal.WithLabelValues(kind).Inc()
}

// Message counts a stored message. The author of a message of a user is what the personal agent says;
// anything but human, and no author, is agent.
func Message(role string, author *poppy.Author) {
	authorType := poppy.AuthorTypeAgent
	if author != nil && author.Type == poppy.AuthorTypeHuman {
		authorType = poppy.AuthorTypeHuman
	}
	messageTotal.WithLabelValues(role, authorType).Inc()
}
