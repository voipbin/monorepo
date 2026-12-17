package messagehandler

import (
	"context"
	"strings"

	cmoutboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/dongri/phonenumber"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// The reasons of a refused destination. They are the label values of the destination rejected counter.
const (
	rejectInvalidType   = "invalid_type"
	rejectInvalidFormat = "invalid_format"
	rejectUndetermined  = "undetermined"
	rejectNoConfig      = "no_config"
	rejectEmpty         = "empty"
	rejectMismatch      = "mismatch"
)

// prepareDestinations checks the format of the destinations without any call to another service. It works on a copy
// and never changes the addresses of the caller.
//
// The rules are the rules of prepareSource: an empty type is read as tel, any other type is refused, the raw text is
// checked, normalized and validated as an E.164 phone number. The result holds the type tel and the normalized target
// of every destination, in the order of the input.
func prepareDestinations(customerID uuid.UUID, destinations []commonaddress.Address) ([]commonaddress.Address, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "prepareDestinations",
		"customer_id": customerID,
	})

	res := make([]commonaddress.Address, 0, len(destinations))
	for i, d := range destinations {
		if d.Type != commonaddress.TypeNone && d.Type != commonaddress.TypeTel {
			log.Infof("The destination type is not tel. index: %d, type: %s", i, d.Type)
			promDestinationRejectedTotal.WithLabelValues(rejectInvalidType).Inc()
			return nil, cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_TYPE_INVALID", "The type of a destination must be tel.")
		}

		target := strings.TrimSpace(d.Target)
		invalid := cerrors.InvalidArgument(commonoutline.ServiceNameMessageManager, "DESTINATION_INVALID", "A destination must be a phone number in E.164 format.")
		if !sourceRawPattern.MatchString(target) {
			log.Infof("The destination is not a phone number. index: %d", i)
			promDestinationRejectedTotal.WithLabelValues(rejectInvalidFormat).Inc()
			return nil, invalid
		}

		normalized, err := commonaddress.NormalizeTarget(commonaddress.TypeTel, target)
		if err != nil {
			log.Infof("Could not normalize the destination. index: %d", i)
			promDestinationRejectedTotal.WithLabelValues(rejectInvalidFormat).Inc()
			return nil, invalid
		}
		if errValidate := commonaddress.ValidateTarget(commonaddress.TypeTel, normalized); errValidate != nil {
			log.Infof("The destination is not in E.164 format. index: %d", i)
			promDestinationRejectedTotal.WithLabelValues(rejectInvalidFormat).Inc()
			return nil, invalid
		}

		d.Type = commonaddress.TypeTel
		d.Target = normalized
		res = append(res, d)
	}

	return res, nil
}

// loadOutboundConfigs reads the outbound config rows of the customer, once for a request. The result is shared by the
// destination check and the source resolution. When needed is false (an internal system customer that gives its source)
// nothing reads the rows and the lookup is skipped.
//
// A failed lookup is an error and never a pass: the destination check cannot be answered without the config.
func (h *messageHandler) loadOutboundConfigs(ctx context.Context, customerID uuid.UUID, needed bool) ([]cmoutboundconfig.OutboundConfig, error) {
	if !needed {
		return nil, nil
	}

	cfgs, err := h.reqHandler.CallV1OutboundConfigList(ctx, customerID, 1, "")
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"func":        "loadOutboundConfigs",
			"customer_id": customerID,
		}).Errorf("Could not get the outbound config. err: %v", err)
		return nil, cerrors.Internal(commonoutline.ServiceNameMessageManager, "DESTINATION_LOOKUP_FAILED", "The destination could not be verified.").Wrap(err)
	}

	return cfgs, nil
}

// needsOutboundConfigs tells whether the request reads the outbound config: every customer except an internal system
// customer is checked against the whitelist, and a request without a source needs the default source of the config.
func needsOutboundConfigs(customerID uuid.UUID, preparedSource *commonaddress.Address) bool {
	return !cucustomer.IsInternalSystemID(customerID) || preparedSource == nil
}

// checkDestinations returns nil when every destination is allowed by the destination whitelist of the customer. The
// destinations must be the result of prepareDestinations. The rules and their order are the rules of the outgoing calls
// (bin-call-manager ValidateDestination): an internal system customer passes, a country that cannot be determined is
// refused, no config or an empty whitelist is refused, and a country that is not in the whitelist is refused. The check
// stops at the first refused destination, so the whole request is refused and one reason is counted.
func (h *messageHandler) checkDestinations(customerID uuid.UUID, cfgs []cmoutboundconfig.OutboundConfig, destinations []commonaddress.Address) error {
	if cucustomer.IsInternalSystemID(customerID) {
		return nil
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "checkDestinations",
		"customer_id": customerID,
	})

	for i, d := range destinations {
		country := getCountry(d.Target)

		reason := ""
		switch {
		case country == "":
			reason = rejectUndetermined
		case len(cfgs) == 0:
			reason = rejectNoConfig
		case len(cfgs[0].DestinationWhitelist) == 0:
			reason = rejectEmpty
		case !containsCountry(cfgs[0].DestinationWhitelist, country):
			reason = rejectMismatch
		}
		if reason == "" {
			continue
		}

		log.Infof("The destination is not allowed; denying. index: %d, country: %q, reason: %s", i, country, reason)
		promDestinationRejectedTotal.WithLabelValues(reason).Inc()
		return cerrors.PermissionDenied(commonoutline.ServiceNameMessageManager, "DESTINATION_NOT_WHITELISTED", "The destination is not allowed for the outbound messages of this customer. Check the destination number and the outbound configuration.")
	}

	return nil
}

func containsCountry(whitelist []string, country string) bool {
	for _, allowed := range whitelist {
		if allowed == country {
			return true
		}
	}
	return false
}

// getCountry returns the ISO 3166 alpha-2 country code (lowercase) of an E.164 phone number, or "" when it cannot be
// determined. It is the same call as getCountry of bin-call-manager (callhandler/validate.go): the leading "+" is
// removed because the library expects digits only, and landline numbers are recognised.
func getCountry(number string) string {
	digits := strings.TrimPrefix(number, "+")
	country := phonenumber.GetISO3166ByNumber(digits, true)

	return strings.ToLower(country.Alpha2)
}
