package listenhandler

import (
	"monorepo/bin-common-handler/models/sock"

	"github.com/sirupsen/logrus"
)

// The bodies of the case and case note create requests hold what a customer or a
// visitor wrote (email address, name, detail, note text), so their log fields
// hold the metadata only. The other requests are logged as they are.

// isCaseContentRequest uses the patterns and methods of the dispatch in
// processRequest.
func isCaseContentRequest(m *sock.Request) bool {
	if m.Method != sock.RequestMethodPost {
		return false
	}

	return regV1Cases.MatchString(m.URI) || regV1CasesIDNotes.MatchString(m.URI)
}

// requestForLog returns what is logged of the request.
func requestForLog(m *sock.Request) any {
	if !isCaseContentRequest(m) {
		return m
	}

	return logrus.Fields{
		"uri":        m.URI,
		"method":     m.Method,
		"publisher":  m.Publisher,
		"data_type":  m.DataType,
		"request_id": m.RequestID,
		"data_len":   len(m.Data),
	}
}

// responseForLog returns what is logged of the response to the request.
func responseForLog(m *sock.Request, res *sock.Response) any {
	if !isCaseContentRequest(m) || res == nil {
		return res
	}

	return logrus.Fields{
		"status_code": res.StatusCode,
		"data_type":   res.DataType,
		"data_len":    len(res.Data),
	}
}
