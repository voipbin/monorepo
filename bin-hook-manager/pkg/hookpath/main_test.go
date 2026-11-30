package hookpath

import "testing"

func Test_Redact(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		expect string
	}{
		{"account path with the secret", "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c/SECRETVALUE/cstalk/message", "/v1.0/conversation/accounts/e8f5795a-e6eb-11ec-bb81-c3cec34bd99c"},
		{"account path with a query", "/v1.0/conversation/accounts/abc/SECRETVALUE/cstalk/message?hub.verify_token=T", "/v1.0/conversation/accounts/abc"},
		{"account path without the secret", "/v1.0/conversation/accounts/abc", "/v1.0/conversation/accounts/abc"},
		{"account path with a query and no secret", "/v1.0/conversation/accounts/abc?hub.verify_token=T", "/v1.0/conversation/accounts/abc"},
		{"trailing slash after the id", "/v1.0/conversation/accounts/abc/", "/v1.0/conversation/accounts/abc"},
		{"another service path is kept", "/v1.0/billing/paddle", "/v1.0/billing/paddle"},
		{"another service path loses the query", "/v1.0/messages/x?token=T", "/v1.0/messages/x"},
		{"double slash before the version", "//v1.0/conversation/accounts/abc/SECRETVALUE/cstalk/message", "//v1.0/conversation/accounts/abc"},
		{"no version segment", "/conversation/accounts/abc/SECRETVALUE", "/conversation/accounts/abc"},
		{"misspelled service segment", "/v1.0/Conversation/accounts/abc/SECRETVALUE/cstalk/message", "/v1.0/Conversation/accounts/abc"},
		{"misspelled accounts segment", "/v1.0/conversation/account/abc/SECRETVALUE/cstalk/message", "/v1.0/conversation/account/abc"},
		{"mixed case pair without the counseling segment", "/v1.0/Conversation/Accounts/abc/SECRETVALUE", "/v1.0/Conversation/Accounts/abc"},
		{"empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Redact(tt.path); got != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, got)
			}
		})
	}
}

func Test_IsKakaoTalk(t *testing.T) {
	tests := []struct {
		path   string
		expect bool
	}{
		{"/v1.0/conversation/accounts/abc/SECRET/cstalk/message", true},
		{"/v1.0/conversation/accounts/abc/SECRET/cstalk/message/", true},
		{"/v1.0/conversation/accounts/abc/SECRET//cstalk/reference", true},
		{"/v1.0/conversation/accounts/abc/cstalk", true},
		{"/v1.0/conversation/accounts/abc/SECRET", false},
		{"/v1.0/conversation/accounts/abc", false},
		{"/v1.0/conversation/accounts/cstalk", false},
		{"/v1.0/conversation/accounts/abc/SECRET/cstalkfoo/message", false},
		{"/v1.0/conversation/accounts/abc/SECRET/CSTALK/message", false},
		{"/v1.0/conversation/customers/abc/line/cstalk", false},
		{"/v1.0/billing/accounts/abc/cstalk", false},
		{"/v1.0/cstalk/conversation/accounts/abc", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsKakaoTalk(tt.path); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}
