package signinhandler

import (
	"context"
	"testing"
)

// an approval needs exactly one of a number and an address
func Test_DeviceCodeApprove_account(t *testing.T) {
	f := newFixture(t)

	for _, account := range [][2]string{{"", ""}, {testPhone, testEmail}} {
		if _, err := f.signin.DeviceCodeApprove(context.Background(), f.poppy.ID, "ABCD-EFGH", account[0], account[1], []string{"orders.read"}); err == nil {
			t.Errorf("Wrong match. expect: error, account: %v", account)
		}
	}
}
