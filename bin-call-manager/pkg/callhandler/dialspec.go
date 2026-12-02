package callhandler

import (
	"fmt"
	"strings"

	"github.com/sirupsen/logrus"

	rmprovider "monorepo/bin-route-manager/models/provider"

	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/models/dialspec"
)

// BuildDialSpec derives, from a provider and a destination target, what an outgoing call to that provider
// puts on the wire: the request URI, the Asterisk dial string, the provider tech headers that are applied
// or refused, and the codec header.
//
// It is a pure function. The real dial (getDialURITel and createChannelOutgoing) and the dial preview use
// this one function, so the preview can not differ from the real call.
func BuildDialSpec(pr *rmprovider.Provider, target string, log *logrus.Entry) *dialspec.DialSpec {
	userPart := pr.TechPrefix + target + pr.TechPostfix
	requestURI := fmt.Sprintf("sip:%s@%s;transport=%s", userPart, pr.Hostname, constTransportUDP)

	techVariables := map[string]string{}
	appliedNames, skippedNames := mergeTechHeadersNamed(techVariables, pr.TechHeaders, log)

	headers := make([]dialspec.Header, 0, len(appliedNames))
	for _, name := range appliedNames {
		headers = append(headers, dialspec.Header{Name: name, Value: pr.TechHeaders[name]})
	}
	if skippedNames == nil {
		skippedNames = []string{}
	}

	res := &dialspec.DialSpec{
		RequestURI:     requestURI,
		DialString:     fmt.Sprintf("pjsip/%s/%s", pjsipEndpointOutgoing, requestURI),
		Headers:        headers,
		SkippedHeaders: skippedNames,
		Codecs:         pr.Codecs,
		TechVariables:  techVariables,
	}
	if pr.Codecs != "" && !strings.ContainsAny(pr.Codecs, "\r\n") {
		res.CodecHeader = &dialspec.Header{Name: common.SIPHeaderCodecs, Value: pr.Codecs}
	}

	return res
}
