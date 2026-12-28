package poppy

import "testing"

func Test_SignInChange_IsEmpty_MethodEnabled(t *testing.T) {
	on := true
	if !(SignInChange{}).IsEmpty() {
		t.Errorf("Wrong match. expect: empty")
	}
	for _, c := range []SignInChange{{Enabled: &on}, {PhoneEnabled: &on}, {EmailEnabled: &on}} {
		if c.IsEmpty() {
			t.Errorf("Wrong match. expect: not empty, %+v", c)
		}
	}

	p := &Poppy{SignInEnabled: true}
	if !p.MethodEnabled(SignInMethodPhone) || p.MethodEnabled(SignInMethodEmail) || p.MethodEnabled("") {
		t.Errorf("Wrong match. phone only")
	}
	p = &Poppy{SignInEmailEnabled: true}
	if p.MethodEnabled(SignInMethodPhone) || !p.MethodEnabled(SignInMethodEmail) {
		t.Errorf("Wrong match. email only")
	}
}
