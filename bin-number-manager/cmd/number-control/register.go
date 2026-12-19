package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"monorepo/bin-common-handler/pkg/controlcli"
	"monorepo/bin-number-manager/models/number"
	"monorepo/bin-number-manager/pkg/numberhandler"
)

// registerNumberPattern is an E.164 number: a plus sign, a country code that does not start with 0, and at most 15
// digits in total.
var registerNumberPattern = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// registerBillingNotice is printed to stderr after a number is registered.
const registerBillingNotice = "note: the number is registered without a purchase and without a provider. " +
	"It is billed like a purchased number when the customer is on a metered plan, and the monthly renewal " +
	"deletes it when the balance is not enough. A customer on the unlimited plan is not affected."

func cmdRegister() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "register",
		Short: "Register a phone number that the customer already owns (no purchase, no provider call)",
		Long: "Register records a phone number that the customer already owns, for example a number of an existing SIP trunk.\n" +
			"The number is stored as a normal active number without a provider, so it can be used as the source of an outgoing call\n" +
			"and as the destination of an incoming call. Nothing is bought, no provider is called and the balance is not checked.\n" +
			"Deleting the number never calls a provider.\n\n" +
			"The command writes the number record only. It does not check that the customer exists.",
		RunE: runRegister,
	}

	flags := cmd.Flags()
	flags.String("customer-id", "", "Customer ID (required)")
	flags.String("number", "", "Phone number in E.164 format, e.g. +14155550123 (required)")
	flags.String("call-flow-id", "", "Call flow ID that handles the incoming calls of the number")
	flags.String("message-flow-id", "", "Message flow ID")
	flags.String("name", "", "Number name")
	flags.String("detail", "", "Description")

	return cmd
}

func runRegister(cmd *cobra.Command, args []string) error {
	customerID, err := controlcli.ResolveUUID(viper.GetString("customer-id"), "Customer ID")
	if err != nil {
		return errors.Wrap(err, "invalid customer ID")
	}

	num, err := controlcli.ResolveString(viper.GetString("number"), "Phone number")
	if err != nil {
		return errors.Wrap(err, "invalid phone number")
	}
	if errValidate := validateRegisterNumber(num); errValidate != nil {
		return errors.Wrap(errValidate, "invalid phone number")
	}

	callFlowID, err := parseOptionalUUID(viper.GetString("call-flow-id"))
	if err != nil {
		return errors.Wrap(err, "invalid call-flow-id")
	}
	messageFlowID, err := parseOptionalUUID(viper.GetString("message-flow-id"))
	if err != nil {
		return errors.Wrap(err, "invalid message-flow-id")
	}

	handler, err := initHandler()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	res, err := registerNumber(context.Background(), handler, customerID, num, callFlowID, messageFlowID, viper.GetString("name"), viper.GetString("detail"))
	if err != nil {
		return errors.Wrap(err, "failed to register number")
	}

	fmt.Fprintln(os.Stderr, registerBillingNotice)
	return controlcli.PrintJSON(res)
}

// parseOptionalUUID parses a flow id option. An empty value is uuid.Nil, a value that is not a UUID is an error so that
// a mistyped flow id does not register a number without a flow.
func parseOptionalUUID(v string) (uuid.UUID, error) {
	if v == "" {
		return uuid.Nil, nil
	}
	res, err := uuid.FromString(v)
	if err != nil {
		return uuid.Nil, fmt.Errorf("the value is not a UUID")
	}

	return res, nil
}

// validateRegisterNumber checks the number of the register command. The virtual number range is created with
// "create --virtual-number", not registered.
func validateRegisterNumber(num string) error {
	if !registerNumberPattern.MatchString(num) {
		return fmt.Errorf("the number must be in E.164 format, a plus sign followed by 7 to 15 digits that do not start with 0")
	}
	if strings.HasPrefix(num, number.VirtualNumberPrefix) {
		return fmt.Errorf("the numbers starting with %s are virtual numbers: use 'create --virtual-number'", number.VirtualNumberPrefix)
	}

	return nil
}

// registerNumber registers an owned number. The values that make the number usable as an outgoing source are fixed
// here and are not options: the type is normal, the status is active, and the provider name is empty, because a
// number with a provider name is released at the provider when it is deleted.
func registerNumber(
	ctx context.Context,
	handler numberhandler.NumberHandler,
	customerID uuid.UUID,
	num string,
	callFlowID uuid.UUID,
	messageFlowID uuid.UUID,
	name string,
	detail string,
) (*number.Number, error) {
	if err := validateRegisterNumber(num); err != nil {
		return nil, err
	}

	return handler.Register(
		ctx,
		customerID,
		num,
		callFlowID,
		messageFlowID,
		name,
		detail,
		number.TypeNormal,
		number.ProviderNameNone,
		"",
		number.StatusActive,
		false,
		false,
	)
}
