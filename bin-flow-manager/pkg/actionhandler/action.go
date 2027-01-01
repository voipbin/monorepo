package actionhandler

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-flow-manager/models/action"
)

// ValidateActions validates actions
func (h *actionHandler) ValidateActions(actions []action.Action) error {

	for _, a := range actions {
		found := false
		for _, at := range action.TypeListAll {
			if a.Type == at {
				found = true
				break
			}
		}

		if !found {
			return cerrors.InvalidArgument(
				commonoutline.ServiceNameFlowManager,
				"INVALID_ACTION_TYPE",
				fmt.Sprintf("not supported action type: %s", a.Type),
			)
		}

		// validate anonymous option for call and connect actions
		switch a.Type {
		case action.TypeCall:
			var opt action.OptionCall
			if err := action.ParseOption(a.Option, &opt); err != nil {
				logrus.WithField("action", a).Warnf("Could not parse call action option for anonymous validation. err: %v", err)
			} else if opt.Anonymous != "" {
				if !action.ValidateAnonymous(opt.Anonymous) {
					return cerrors.InvalidArgument(
						commonoutline.ServiceNameFlowManager,
						"INVALID_ANONYMOUS_VALUE",
						fmt.Sprintf("invalid anonymous value for call action: %s", opt.Anonymous),
					)
				}
			}
		case action.TypeSMSCodeIssue:
			if err := action.ValidateSMSCodeLength(a.Option); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_SMS_CODE_LENGTH",
					fmt.Sprintf("invalid code_length for sms_code_issue action: %v", err),
				)
			}
		case action.TypeVerificationCheck:
			if err := action.ValidateVerificationCheck(a.Option, a.ID); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_VERIFICATION_CHECK_OPTION",
					fmt.Sprintf("invalid option for verification_check action: %v", err),
				)
			}
		case action.TypeEmailCollect:
			if err := action.ValidateEmailCollect(a.Option); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_EMAIL_COLLECT_OPTION",
					fmt.Sprintf("invalid option for email_collect action: %v", err),
				)
			}
		case action.TypeEmailVerification:
			if err := action.ValidateEmailVerification(a.Option, a.ID, true); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_EMAIL_VERIFICATION_OPTION",
					fmt.Sprintf("invalid option for email_verification action: %v", err),
				)
			}
		case action.TypePhoneNumberCollect:
			if err := action.ValidatePhoneNumberCollect(a.Option); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_PHONE_NUMBER_COLLECT_OPTION",
					fmt.Sprintf("invalid option for phone_number_collect action: %v", err),
				)
			}
		case action.TypeVisitorVerification:
			if err := action.ValidateVisitorVerification(a.Option, a.ID); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_VISITOR_VERIFICATION_OPTION",
					fmt.Sprintf("invalid option for visitor_verification action: %v", err),
				)
			}
		case action.TypeSMSVerification:
			if err := action.ValidateSMSVerification(a.Option, a.ID, true); err != nil {
				return cerrors.InvalidArgument(
					commonoutline.ServiceNameFlowManager,
					"INVALID_SMS_VERIFICATION_OPTION",
					fmt.Sprintf("invalid option for sms_verification action: %v", err),
				)
			}
		case action.TypeConnect:
			var opt action.OptionConnect
			if err := action.ParseOption(a.Option, &opt); err != nil {
				logrus.WithField("action", a).Warnf("Could not parse connect action option for anonymous validation. err: %v", err)
			} else if opt.Anonymous != "" {
				if !action.ValidateAnonymous(opt.Anonymous) {
					return cerrors.InvalidArgument(
						commonoutline.ServiceNameFlowManager,
						"INVALID_ANONYMOUS_VALUE",
						fmt.Sprintf("invalid anonymous value for connect action: %s", opt.Anonymous),
					)
				}
			}
		}
	}

	return nil
}

// ActionFetchGet gets the action from the remote.
func (h *actionHandler) ActionFetchGet(ctx context.Context, act *action.Action, activeflowID uuid.UUID, referenceID uuid.UUID) ([]action.Action, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "ActionFetchGet",
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})

	tmpOption, err := json.Marshal(act.Option)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal the option. action_id: %s", act.ID)
	}

	var option action.OptionFetch
	if err := json.Unmarshal(tmpOption, &option); err != nil {
		log.Errorf("Could not unmarshal the option. err: %v", err)
		return nil, err
	}

	// create a request body
	reqBody, err := json.Marshal(map[string]interface{}{
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})
	if err != nil {
		log.Errorf("Could not create a request body. err: %v", err)
		return nil, err
	}

	// set the HTTP method, url, and request body
	req, err := http.NewRequestWithContext(ctx, option.EventMethod, option.EventURL, bytes.NewBuffer(reqBody))
	if err != nil {
		err = withoutURL(err)
		log.Errorf("Could not create a request. err: %v", err)
		return nil, errors.Wrap(err, "could not create a request")
	}

	// set the request header Content-Type for json
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := h.httpClient.Do(req)
	if err != nil {
		err = withoutURL(err)
		log.Errorf("Could not get correct result. err: %v", err)
		return nil, errors.Wrap(err, "could not send the request")
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wrong status return. stauts: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, fetchMaxBodySize+1))
	if err != nil {
		log.Errorf("Could not get the result. err: %v", err)
		return nil, err
	}
	if len(body) > fetchMaxBodySize {
		return nil, fmt.Errorf("the response body exceeds the limit. limit: %d", fetchMaxBodySize)
	}

	var res []action.Action
	if err := json.Unmarshal(body, &res); err != nil {
		log.Errorf("Could not unmarshal the result. body_size: %d, err: %v", len(body), err)
		return nil, err
	}

	return res, nil
}

// withoutURL drops the URL from an error of net/http, because its query may hold a secret.
func withoutURL(err error) error {
	var urlErr *url.Error
	if stderrors.As(err, &urlErr) {
		return urlErr.Err
	}

	return err
}
