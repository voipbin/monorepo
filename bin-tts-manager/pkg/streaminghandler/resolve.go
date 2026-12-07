package streaminghandler

import (
	"strings"

	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/pkg/envsecret"

	"monorepo/bin-tts-manager/internal/configkeys"
	"monorepo/bin-tts-manager/models/streaming"
)

// localTTSLanguages are the base languages that the local provider serves.
var localTTSLanguages = map[string]bool{"en": true, "es": true}

// localTTSEndpointFromEnv returns the local TTS endpoint of the environment, or "" when there is none.
func localTTSEndpointFromEnv() string {
	v, _ := envsecret.Lookup(configkeys.EnvLocalTTSEndpoint)
	return v
}

// baseLanguage returns the lower case language part of a tag ("en-US" gives "en").
func baseLanguage(language string) string {
	l := strings.ToLower(strings.TrimSpace(language))
	if i := strings.IndexAny(l, "-_"); i >= 0 {
		l = l[:i]
	}

	return l
}

// ResolveProvider returns the provider that is used for the request and whether it differs from the
// requested one. Only piper is ever changed: a language other than en and es, or no local endpoint,
// gives the explicit value elevenlabs (what an empty provider means, slin16), never an empty string.
func (h *streamingHandler) ResolveProvider(provider string, language string) (string, bool) {
	if streaming.VendorName(provider) != streaming.VendorNamePiper {
		return provider, false
	}

	var reason string
	switch {
	case h.localEndpoint == "":
		reason = "no_endpoint"
	case !localTTSLanguages[baseLanguage(language)]:
		reason = "language"
	default:
		return provider, false
	}

	promProviderFallbackTotal.WithLabelValues(provider, reason).Inc()
	logrus.WithFields(logrus.Fields{
		"func":     "ResolveProvider",
		"provider": provider,
		"language": language,
		"reason":   reason,
	}).Infof("piper_fallback. The local TTS is not used for this request. reason: %s", reason)

	return string(streaming.VendorNameElevenlabs), true
}
