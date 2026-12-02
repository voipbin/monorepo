package callhandler

import (
	"context"
	"reflect"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmprovider "monorepo/bin-route-manager/models/provider"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
)

// Test_createChannelOutgoing_golden pins the dial string and the complete channel variable map that
// createChannelOutgoing hands to StartChannel. It exists to prove that moving the provider dial
// derivation into BuildDialSpec does not change what is dialed.
func Test_createChannelOutgoing_golden(t *testing.T) {
	const (
		goldenCallID     = "9a1b2c3d-0000-4000-8000-0000000017a1"
		goldenChannelID  = "9a1b2c3d-0000-4000-8000-0000000017a2"
		goldenRouteID    = "9a1b2c3d-0000-4000-8000-0000000017a3"
		goldenProviderID = "9a1b2c3d-0000-4000-8000-0000000017a4"
	)
	routeID := uuid.FromStringOrNil(goldenRouteID)
	providerID := uuid.FromStringOrNil(goldenProviderID)

	tests := []struct {
		name string

		provider  *rmprovider.Provider
		anonymous bool
		metadata  map[string]any

		expectDial string
		expectVars map[string]string
	}{
		{
			name: "no tech headers, no codecs",
			provider: &rmprovider.Provider{
				Hostname: "carrier.example.com",
			},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "prefix, postfix, tech headers and provider codecs",
			provider: &rmprovider.Provider{
				Hostname:    "carrier.example.com",
				TechPrefix:  "0011#",
				TechPostfix: "#x",
				TechHeaders: map[string]string{"X-Account": "acct-1", "X-Route": "r2"},
				Codecs:      "PCMU,PCMA",
			},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:0011#+821000000001#x@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,X-Account)":           "acct-1",
				"PJSIP_HEADER(add,X-Route)":             "r2",
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"PJSIP_HEADER(add,VBOUT-CODECS)":        "PCMU,PCMA",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "tech headers with reserved and malformed keys",
			provider: &rmprovider.Provider{
				Hostname: "carrier.example.com",
				TechHeaders: map[string]string{
					"X-Keep":              "ok",
					"VB-CALL-ID":          "evil",
					"VBOUT-CODECS":        "G729",
					"CALLERID(num)":       "evil",
					"Bad(Key":             "x",
					"X-Crlf":              "a\r\nb",
					"":                    "empty",
					"P-Asserted-Identity": "evil",
				},
			},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,X-Keep)":              "ok",
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "call metadata codecs only",
			provider: &rmprovider.Provider{
				Hostname: "carrier.example.com",
			},
			metadata:   map[string]any{call.MetadataKeyCodecs: "G722"},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"PJSIP_HEADER(add,VBOUT-CODECS)":        "G722",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "provider codecs win over call metadata codecs",
			provider: &rmprovider.Provider{
				Hostname: "carrier.example.com",
				Codecs:   "PCMA",
			},
			metadata:   map[string]any{call.MetadataKeyCodecs: "G722"},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"PJSIP_HEADER(add,VBOUT-CODECS)":        "PCMA",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "provider codecs with CRLF are dropped",
			provider: &rmprovider.Provider{
				Hostname: "carrier.example.com",
				Codecs:   "PCMA\r\nX: y",
			},
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"CALLERID(name)":                        "src name",
				"CALLERID(num)":                         "+14150000100",
			},
		},
		{
			name: "anonymous call with tech headers and codecs",
			provider: &rmprovider.Provider{
				Hostname:    "carrier.example.com",
				TechHeaders: map[string]string{"X-Account": "acct-1", "Privacy": "none"},
				Codecs:      "PCMU",
			},
			anonymous:  true,
			expectDial: "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
			expectVars: map[string]string{
				"PJSIP_HEADER(add,X-Account)":           "acct-1",
				"PJSIP_HEADER(add,VBOUT-SDP_Transport)": "RTP/AVP",
				"PJSIP_HEADER(add,VBOUT-CODECS)":        "PCMU",
				"CALLERID(name)":                        "Anonymous",
				"CALLERID(num)":                         "anonymous",
				"CALLERID(pres)":                        "prohib",
				"PJSIP_HEADER(add,P-Asserted-Identity)": "<tel:+14150000100>",
				"PJSIP_HEADER(add,Privacy)":             "id",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCov2bHandler(t)
			ctx := context.Background()

			data := map[call.DataType]string{}
			if tt.anonymous {
				data[call.DataTypeAnonymous] = "true"
			}
			c := &call.Call{
				Identity:    commonidentity.Identity{ID: uuid.FromStringOrNil(goldenCallID)},
				ChannelID:   goldenChannelID,
				Source:      commonaddress.Address{Type: commonaddress.TypeTel, Target: "+14150000100", TargetName: "src name"},
				Destination: commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821000000001"},
				Data:        data,
				Metadata:    tt.metadata,
				DialrouteID: routeID,
				Dialroutes:  []rmroute.Route{{ID: routeID, ProviderID: providerID}},
			}

			m.req.EXPECT().RouteV1ProviderGet(ctx, providerID).Return(tt.provider, nil)
			m.channel.EXPECT().StartChannel(ctx, requesthandler.AsteriskIDCall, goldenChannelID, gomock.Any(), tt.expectDial, "", "", "", gomock.Any()).
				DoAndReturn(func(_ context.Context, _, _, _, _, _, _, _ string, vars map[string]string) (*channel.Channel, error) {
					if !reflect.DeepEqual(vars, tt.expectVars) {
						t.Errorf("Wrong channel variables.\nexpect: %v\ngot: %v", tt.expectVars, vars)
					}
					return &channel.Channel{}, nil
				})

			if err := h.createChannelOutgoing(ctx, c); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}
