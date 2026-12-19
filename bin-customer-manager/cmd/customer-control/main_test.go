package main

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// setViperKeys sets the given keys as overrides and restores them when the
// test ends. viper has no API to delete a key, so a nil override is used to
// release a key that was not set before.
func setViperKeys(t *testing.T, keys map[string]any) {
	t.Helper()

	for key, val := range keys {
		wasSet := viper.IsSet(key)
		old := viper.Get(key)
		viper.Set(key, val)

		t.Cleanup(func() {
			if wasSet {
				viper.Set(key, old)
				return
			}
			viper.Set(key, nil)
		})
	}
}

// Test_run_validationErrors covers the argument checks that run before any
// connection is opened. The expected messages and viper keys are written out
// here independently of the command source.
func Test_run_validationErrors(t *testing.T) {
	validID := "9d8e7f60-0000-4000-8000-0000000000a1"
	validBilling := "9d8e7f60-0000-4000-8000-0000000000a2"

	tests := []struct {
		name      string
		run       func(cmd *cobra.Command, args []string) error
		keys      map[string]any
		expectErr string
	}{
		{
			name:      "create without email",
			run:       runCreate,
			keys:      map[string]any{"email": ""},
			expectErr: "invalid email: Email is required",
		},
		{
			name:      "update with a bad id",
			run:       runUpdate,
			keys:      map[string]any{"id": "bad", "email": "customer-a@example.com"},
			expectErr: "invalid customer ID: invalid format for Customer ID: 'bad' is not a valid UUID",
		},
		{
			name:      "update without email",
			run:       runUpdate,
			keys:      map[string]any{"id": validID, "email": ""},
			expectErr: "invalid email: Email is required",
		},
		{
			name:      "update billing account with a bad id",
			run:       runUpdateBillingAccount,
			keys:      map[string]any{"id": "", "billing-account-id": validBilling},
			expectErr: "invalid customer ID: Customer ID is required",
		},
		{
			name:      "update billing account with a bad billing account id",
			run:       runUpdateBillingAccount,
			keys:      map[string]any{"id": validID, "billing-account-id": "bad"},
			expectErr: "invalid billing account ID: invalid format for Billing Account ID: 'bad' is not a valid UUID",
		},
		{
			name:      "get with a bad id",
			run:       runGet,
			keys:      map[string]any{"id": "bad"},
			expectErr: "invalid customer ID: invalid format for Customer ID: 'bad' is not a valid UUID",
		},
		{
			name:      "delete with a bad id",
			run:       runDelete,
			keys:      map[string]any{"id": ""},
			expectErr: "invalid customer ID: Customer ID is required",
		},
		{
			name:      "freeze with a bad id",
			run:       runFreeze,
			keys:      map[string]any{"id": "bad"},
			expectErr: "invalid customer ID: invalid format for Customer ID: 'bad' is not a valid UUID",
		},
		{
			name:      "recover with a bad id",
			run:       runRecover,
			keys:      map[string]any{"id": ""},
			expectErr: "invalid customer ID: Customer ID is required",
		},
		{
			name:      "set identity verification with a bad id",
			run:       runSetIdentityVerification,
			keys:      map[string]any{"id": "bad", "status": "verified"},
			expectErr: "invalid customer ID: invalid format for Customer ID: 'bad' is not a valid UUID",
		},
		{
			name:      "set identity verification without status",
			run:       runSetIdentityVerification,
			keys:      map[string]any{"id": validID, "status": ""},
			expectErr: "invalid status: Status is required",
		},
		{
			name:      "set identity verification with an undefined status",
			run:       runSetIdentityVerification,
			keys:      map[string]any{"id": validID, "status": "approved"},
			expectErr: "invalid status 'approved': must be one of none, pending, verified, rejected",
		},
		{
			name:      "accesskey create with a bad customer id",
			run:       runAccesskeyCreate,
			keys:      map[string]any{"customer-id": "bad", "name": "key", "expire": ""},
			expectErr: "invalid customer ID: invalid format for Customer ID: 'bad' is not a valid UUID",
		},
		{
			name:      "accesskey create without name",
			run:       runAccesskeyCreate,
			keys:      map[string]any{"customer-id": validID, "name": "", "expire": ""},
			expectErr: "invalid name: Name is required",
		},
		{
			name:      "accesskey create with a bad expire",
			run:       runAccesskeyCreate,
			keys:      map[string]any{"customer-id": validID, "name": "key", "expire": "tomorrow"},
			expectErr: "invalid expire duration format: time: invalid duration \"tomorrow\"",
		},
		{
			name:      "accesskey get with a bad id",
			run:       runAccesskeyGet,
			keys:      map[string]any{"id": "bad"},
			expectErr: "invalid accesskey ID: invalid format for Accesskey ID: 'bad' is not a valid UUID",
		},
		{
			name:      "accesskey update with a bad id",
			run:       runAccesskeyUpdate,
			keys:      map[string]any{"id": ""},
			expectErr: "invalid accesskey ID: Accesskey ID is required",
		},
		{
			name:      "accesskey delete with a bad id",
			run:       runAccesskeyDelete,
			keys:      map[string]any{"id": "bad"},
			expectErr: "invalid accesskey ID: invalid format for Accesskey ID: 'bad' is not a valid UUID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setViperKeys(t, tt.keys)

			err := tt.run(&cobra.Command{}, nil)
			if err == nil || err.Error() != tt.expectErr {
				t.Errorf("Wrong match. expect: %q, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_initCommand_tree(t *testing.T) {
	// initCommand applies the process-wide log settings; restore them
	oldLevel := logrus.GetLevel()
	oldFormatter := logrus.StandardLogger().Formatter
	t.Cleanup(func() {
		logrus.SetLevel(oldLevel)
		logrus.SetFormatter(oldFormatter)
	})

	root := initCommand()

	// the expected commands and the flags each one reads, written out
	// independently of the command source
	tests := []struct {
		path        []string
		flags       []string
		expectValue map[string]string
	}{
		{[]string{"customer", "create"}, []string{"name", "detail", "email", "phone-number", "address", "webhook-method", "webhook-uri"}, map[string]string{"webhook-method": "POST"}},
		{[]string{"customer", "get"}, []string{"id"}, nil},
		{[]string{"customer", "list"}, []string{"limit", "token"}, map[string]string{"limit": "100"}},
		{[]string{"customer", "update"}, []string{"id", "name", "detail", "email", "phone-number", "address", "webhook-method", "webhook-uri"}, map[string]string{"webhook-method": "POST"}},
		{[]string{"customer", "update-billing-account"}, []string{"id", "billing-account-id"}, nil},
		{[]string{"customer", "delete"}, []string{"id"}, nil},
		{[]string{"customer", "freeze"}, []string{"id"}, nil},
		{[]string{"customer", "recover"}, []string{"id"}, nil},
		{[]string{"customer", "set-identity-verification"}, []string{"id", "status"}, nil},
		{[]string{"accesskey", "create"}, []string{"customer-id", "name", "detail", "expire"}, nil},
		{[]string{"accesskey", "get"}, []string{"id"}, nil},
		{[]string{"accesskey", "list"}, []string{"customer-id", "size", "token"}, map[string]string{"size": "10"}},
		{[]string{"accesskey", "update"}, []string{"id", "name", "detail"}, nil},
		{[]string{"accesskey", "delete"}, []string{"id"}, nil},
		{[]string{"migrate"}, nil, nil},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.path, " "), func(t *testing.T) {
			cmd, _, err := root.Find(tt.path)
			if err != nil || cmd == nil || cmd.Name() != tt.path[len(tt.path)-1] {
				t.Fatalf("Wrong match. expect the command to be registered, got: %v, %v", cmd, err)
			}

			for _, name := range tt.flags {
				if cmd.Flags().Lookup(name) == nil {
					t.Errorf("Wrong match. expect the flag %q to be defined", name)
				}
			}
			for name, value := range tt.expectValue {
				flag := cmd.Flags().Lookup(name)
				if flag == nil || flag.DefValue != value {
					t.Errorf("Wrong match. expect the default of %q to be %q, got: %v", name, value, flag)
				}
			}
		})
	}

	// the config flags are defined once on the root
	if root.PersistentFlags().Lookup("database_dsn") == nil {
		t.Errorf("Wrong match. expect the config flags to be bootstrapped on the root")
	}
}
