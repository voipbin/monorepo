package raghandler

import (
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/netguard"
)

// validateSourceURLs refuses the whole request if one of the source URLs is not an http or https URL or
// names an internal IP address. Host names are judged when the document is downloaded.
func validateSourceURLs(sourceURLs []string) error {
	for i, u := range sourceURLs {
		if err := netguard.CheckSourceURL(u); err != nil {
			logrus.WithField("func", "validateSourceURLs").Infof("Refused a source url. index: %d, err: %v", i, err)
			return cerrors.InvalidArgument(
				commonoutline.ServiceNameRagManager,
				"INVALID_SOURCE_URL",
				"The source URL must be an http or https URL of a publicly reachable address.",
			).Wrap(err)
		}
	}

	return nil
}
