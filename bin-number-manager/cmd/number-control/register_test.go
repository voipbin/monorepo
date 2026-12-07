package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-number-manager/models/number"
	"monorepo/bin-number-manager/pkg/cachehandler"
	"monorepo/bin-number-manager/pkg/dbhandler"
	"monorepo/bin-number-manager/pkg/numberhandler"
	"monorepo/bin-number-manager/pkg/providerhandler"
)

const (
	registerTestCustomerID = "5b1e1b3e-8c4a-4f7e-9d0a-2f6a3b9c7d11"
	registerTestFlowID     = "6c2f2c4f-9d5b-4a8f-8e1b-3a7b4c0d8e22"
	registerTestNumber     = "+14155550123" // a fictional number
)

func Test_validateRegisterNumber(t *testing.T) {
	tests := []struct {
		name string

		num string

		expectErr string
	}{
		{name: "e164", num: "+14155550123"},
		{name: "shortest", num: "+1234567"},
		{name: "longest", num: "+123456789012345"},
		{name: "without plus", num: "14155550123", expectErr: "E.164"},
		{name: "leading zero after the plus", num: "+0155550123", expectErr: "E.164"},
		{name: "too short", num: "+123456", expectErr: "E.164"},
		{name: "too long", num: "+1234567890123456", expectErr: "E.164"},
		{name: "letters", num: "+1415555abcd", expectErr: "E.164"},
		{name: "spaces", num: "+1 415 555 0123", expectErr: "E.164"},
		{name: "virtual range", num: "+899123456789", expectErr: "virtual"},
		{name: "reserved virtual range", num: "+899000000001", expectErr: "virtual"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRegisterNumber(tt.num)
			if tt.expectErr == "" {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.expectErr) {
				t.Errorf("Wrong match. expect error containing: %s, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_registerNumber pins the fixed arguments that make a registered number usable as a source and safe to delete.
func Test_registerNumber(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockHandler := numberhandler.NewMockNumberHandler(mc)
	ctx := context.Background()
	customerID := uuid.FromStringOrNil(registerTestCustomerID)
	flowID := uuid.FromStringOrNil(registerTestFlowID)
	expect := &number.Number{Number: registerTestNumber}

	mockHandler.EXPECT().Register(
		ctx,
		customerID,
		registerTestNumber,
		flowID,
		uuid.Nil,
		"main line",
		"owned number",
		number.TypeNormal,
		number.ProviderNameNone,
		"",
		number.StatusActive,
		false,
		false,
	).Return(expect, nil)

	res, err := registerNumber(ctx, mockHandler, customerID, registerTestNumber, flowID, uuid.Nil, "main line", "owned number")
	if err != nil || res != expect {
		t.Errorf("Wrong match. expect: %v, got: %v, err: %v", expect, res, err)
	}
}

func Test_registerNumber_invalidNumberIsNotRegistered(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	// no expectation: Register must not be reached
	mockHandler := numberhandler.NewMockNumberHandler(mc)

	if _, err := registerNumber(context.Background(), mockHandler, uuid.Nil, "+899123456789", uuid.Nil, uuid.Nil, "", ""); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

func Test_cmdRegister_flags(t *testing.T) {
	cmd := cmdRegister()

	if cmd.Use != "register" || cmd.RunE == nil {
		t.Errorf("Wrong match. got use: %s", cmd.Use)
	}
	for _, name := range []string{"customer-id", "number", "call-flow-id", "message-flow-id", "name", "detail"} {
		if f := cmd.Flags().Lookup(name); f == nil || f.Value.Type() != "string" || f.DefValue != "" {
			t.Errorf("Wrong match. flag %s: %v", name, f)
		}
	}

	// type, status and provider are not options: they are what makes the number usable and safe to delete
	for _, name := range []string{"type", "status", "provider-name", "provider"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("Wrong match. flag %s must not exist", name)
		}
	}
}

// Test_register_execute runs the real command without a database: the input validation stops before any connection.
func Test_register_execute(t *testing.T) {
	tests := []struct {
		name string

		args []string

		expectErr string
	}{
		{
			name:      "without customer id",
			args:      []string{"number", "register", "--number", registerTestNumber},
			expectErr: "Customer ID is required",
		},
		{
			name:      "without number",
			args:      []string{"number", "register", "--customer-id", registerTestCustomerID},
			expectErr: "Phone number is required",
		},
		{
			name:      "number is not e164",
			args:      []string{"number", "register", "--customer-id", registerTestCustomerID, "--number", "0415555"},
			expectErr: "E.164",
		},
		{
			name:      "virtual number",
			args:      []string{"number", "register", "--customer-id", registerTestCustomerID, "--number", "+899123456789"},
			expectErr: "virtual",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper(t)
			for _, key := range []string{"CUSTOMER-ID", "CUSTOMER_ID", "NUMBER", "DATABASE_DSN", "REDIS_ADDRESS", "RABBITMQ_ADDRESS"} {
				t.Setenv(key, "")
			}

			origLevel := logrus.GetLevel()
			origFormatter := logrus.StandardLogger().Formatter
			t.Cleanup(func() {
				logrus.SetLevel(origLevel)
				logrus.SetFormatter(origFormatter)
			})

			cmd := initCommand()
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.expectErr) {
				t.Errorf("Wrong match. expect error containing: %s, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_register_e2e registers a number on a real number handler and an in-memory database and then checks the three
// things that the first outgoing call and the clean up need.
func Test_register_e2e(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	name := regexp.MustCompile(`[^A-Za-z0-9_]`).ReplaceAllString(t.Name(), "_")
	sqlDB, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared", name))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	schema, err := os.ReadFile("../../scripts/database_scripts_test/table_numbers.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, errExec := sqlDB.Exec(string(schema)); errExec != nil {
		t.Fatal(errExec)
	}

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().NumberSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockCache.EXPECT().NumberGet(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("miss")).AnyTimes()
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()

	// the provider handler has no expectation: a provider call of the register or of the delete fails the test
	mockProvider := providerhandler.NewMockProviderHandler(mc)

	db := dbhandler.NewHandler(sqlDB, mockCache)
	handler := numberhandler.NewNumberHandler(requesthandler.NewMockRequestHandler(mc), db, mockNotify, mockProvider)

	ctx := context.Background()
	customerID := uuid.FromStringOrNil(registerTestCustomerID)
	flowID := uuid.FromStringOrNil(registerTestFlowID)

	res, err := registerNumber(ctx, handler, customerID, registerTestNumber, flowID, uuid.Nil, "main line", "")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.Type != number.TypeNormal || res.Status != number.StatusActive || res.ProviderName != number.ProviderNameNone || res.ProviderReferenceID != "" {
		t.Errorf("Wrong match. got type: %s, status: %s, provider: %q, reference: %q", res.Type, res.Status, res.ProviderName, res.ProviderReferenceID)
	}
	if res.CallFlowID != flowID || res.CustomerID != customerID || res.Number != registerTestNumber {
		t.Errorf("Wrong match. got: %v", res)
	}

	// the filter set of the source number check of call-manager (getValidatedSourceForOutgoingCall): the registered
	// number must be found with it.
	sourceFilters := map[number.Field]any{
		number.FieldCustomerID: customerID,
		number.FieldNumber:     registerTestNumber,
		number.FieldType:       number.TypeNormal,
		number.FieldStatus:     number.StatusActive,
		number.FieldDeleted:    false,
	}
	found, err := handler.List(ctx, 1, "", sourceFilters)
	if err != nil || len(found) != 1 || found[0].ID != res.ID {
		t.Fatalf("Wrong match. expect the registered number from the source filters, got: %v, err: %v", found, err)
	}

	// the delete does not release anything at a provider
	if _, errDelete := handler.Delete(ctx, res.ID); errDelete != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", errDelete)
	}
	found, err = handler.List(ctx, 1, "", sourceFilters)
	if err != nil || len(found) != 0 {
		t.Errorf("Wrong match. expect: no number after the delete, got: %v, err: %v", found, err)
	}
}

func Test_parseOptionalUUID(t *testing.T) {
	tests := []struct {
		name string

		value string

		expectRes uuid.UUID
		expectErr bool
	}{
		{"empty is nil", "", uuid.Nil, false},
		{"valid", "b1000000-0000-4000-8000-0000000000a1", uuid.FromStringOrNil("b1000000-0000-4000-8000-0000000000a1"), false},
		{"mistyped is an error", "not-a-uuid", uuid.Nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := parseOptionalUUID(tt.value)
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRes, res)
			}
		})
	}
}
