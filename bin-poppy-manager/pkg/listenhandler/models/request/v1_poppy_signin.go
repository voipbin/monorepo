package request

import "github.com/gofrs/uuid"

// V1DataPoppiesIDTokensPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/tokens POST
type V1DataPoppiesIDTokensPost struct {
	Claims map[string]any `json:"claims,omitempty"`
}

// V1DataPoppiesIDAuthorizationCodesPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/authorization-codes POST
type V1DataPoppiesIDAuthorizationCodesPost struct {
	ClientID      string   `json:"client_id,omitempty"`
	PhoneNumber   string   `json:"phone_number,omitempty"`
	Email         string   `json:"email,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	RedirectURI   string   `json:"redirect_uri,omitempty"`
	CodeChallenge string   `json:"code_challenge,omitempty"`
}

// V1DataPoppiesIDAuthorizationCodesRedeemPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/authorization-codes/redeem POST
type V1DataPoppiesIDAuthorizationCodesRedeemPost struct {
	Code         string `json:"code,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	CodeVerifier string `json:"code_verifier,omitempty"`
}

// V1DataPoppiesIDDeviceCodesPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/device-codes POST
type V1DataPoppiesIDDeviceCodesPost struct {
	ClientID string   `json:"client_id,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
}

// V1DataPoppiesIDDeviceCodesUserCodePost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/device-codes/lookup, approve and deny POST.
// PhoneNumber, Email and Scopes are used by approve only.
type V1DataPoppiesIDDeviceCodesUserCodePost struct {
	UserCode    string   `json:"user_code,omitempty"`
	PhoneNumber string   `json:"phone_number,omitempty"`
	Email       string   `json:"email,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
}

// V1DataPoppiesIDDeviceCodesPollPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/device-codes/poll POST
type V1DataPoppiesIDDeviceCodesPollPost struct {
	DeviceCode string `json:"device_code,omitempty"`
	ClientID   string `json:"client_id,omitempty"`
}

// V1DataPoppiesIDRefreshTokensPost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/refresh-tokens/rotate and revoke POST.
// Scopes is used by rotate only.
type V1DataPoppiesIDRefreshTokensPost struct {
	RefreshToken string   `json:"refresh_token,omitempty"`
	ClientID     string   `json:"client_id,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
}

// V1DataPoppiesIDSigningKeysRotatePost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/signing-keys/rotate POST
type V1DataPoppiesIDSigningKeysRotatePost struct {
	CustomerID     uuid.UUID `json:"customer_id"`
	RevokePrevious bool      `json:"revoke_previous,omitempty"`
}

// V1DataPoppiesIDGrantsRevokePost is
// v1 data type request struct for
// /v1/poppies/<poppy-id>/grants/revoke POST
type V1DataPoppiesIDGrantsRevokePost struct {
	CustomerID uuid.UUID `json:"customer_id"`
}
