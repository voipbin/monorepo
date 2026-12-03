package callhandler

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmprovider "monorepo/bin-route-manager/models/provider"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/dialspec"
)

func Test_BuildDialSpec(t *testing.T) {
	tests := []struct {
		name     string
		provider *rmprovider.Provider
		target   string

		expect *dialspec.DialSpec
	}{
		{
			name:     "plain",
			provider: &rmprovider.Provider{Hostname: "carrier.example.com"},
			target:   "+821000000001",
			expect: &dialspec.DialSpec{
				RequestURI:     "sip:+821000000001@carrier.example.com;transport=udp",
				DialString:     "pjsip/" + pjsipEndpointOutgoing + "/sip:+821000000001@carrier.example.com;transport=udp",
				Headers:        []dialspec.Header{},
				SkippedHeaders: []string{},
				TechVariables:  map[string]string{},
			},
		},
		{
			name: "prefix, postfix, sorted headers, skipped names, codecs",
			provider: &rmprovider.Provider{
				Hostname:    "carrier.example.com",
				TechPrefix:  "00#",
				TechPostfix: "#9",
				TechHeaders: map[string]string{
					"X-B": "2", "X-A": "1",
					"VB-CALL-ID": "evil", "Bad(": "x", "X-Crlf": "a\nb", "": "e",
				},
				Codecs: "PCMU,PCMA",
			},
			target: "+821000000001",
			expect: &dialspec.DialSpec{
				RequestURI:     "sip:00#+821000000001#9@carrier.example.com;transport=udp",
				DialString:     "pjsip/" + pjsipEndpointOutgoing + "/sip:00#+821000000001#9@carrier.example.com;transport=udp",
				Headers:        []dialspec.Header{{Name: "X-A", Value: "1"}, {Name: "X-B", Value: "2"}},
				SkippedHeaders: []string{"<empty>", "Bad(", "VB-CALL-ID", "X-Crlf"},
				Codecs:         "PCMU,PCMA",
				CodecHeader:    &dialspec.Header{Name: "VBOUT-CODECS", Value: "PCMU,PCMA"},
				TechVariables:  map[string]string{"PJSIP_HEADER(add,X-A)": "1", "PJSIP_HEADER(add,X-B)": "2"},
			},
		},
		{
			name:     "codecs with LF only give no codec header",
			provider: &rmprovider.Provider{Hostname: "h", Codecs: "PCMU\nX: y"},
			target:   "1",
			expect: &dialspec.DialSpec{
				RequestURI:     "sip:1@h;transport=udp",
				DialString:     "pjsip/" + pjsipEndpointOutgoing + "/sip:1@h;transport=udp",
				Headers:        []dialspec.Header{},
				SkippedHeaders: []string{},
				Codecs:         "PCMU\nX: y",
				TechVariables:  map[string]string{},
			},
		},
		{
			name:     "codecs with CR only give no codec header",
			provider: &rmprovider.Provider{Hostname: "h", Codecs: "PCMU\rX: y"},
			target:   "1",
			expect: &dialspec.DialSpec{
				RequestURI:     "sip:1@h;transport=udp",
				DialString:     "pjsip/" + pjsipEndpointOutgoing + "/sip:1@h;transport=udp",
				Headers:        []dialspec.Header{},
				SkippedHeaders: []string{},
				Codecs:         "PCMU\rX: y",
				TechVariables:  map[string]string{},
			},
		},
		{
			name:     "codecs with CRLF give no codec header",
			provider: &rmprovider.Provider{Hostname: "h", Codecs: "PCMU\r\nX: y"},
			target:   "1",
			expect: &dialspec.DialSpec{
				RequestURI:     "sip:1@h;transport=udp",
				DialString:     "pjsip/" + pjsipEndpointOutgoing + "/sip:1@h;transport=udp",
				Headers:        []dialspec.Header{},
				SkippedHeaders: []string{},
				Codecs:         "PCMU\r\nX: y",
				TechVariables:  map[string]string{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := BuildDialSpec(tt.provider, tt.target, logrus.NewEntry(logrus.New()))
			if !reflect.DeepEqual(res, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", tt.expect, res)
			}
		})
	}
}

func Test_mergeTechHeaders_counts(t *testing.T) {
	dst := map[string]string{}
	applied, skipped := mergeTechHeaders(dst, map[string]string{"X-A": "1", "": "x", "VB-CALL-ID": "y"}, logrus.NewEntry(logrus.New()))
	if applied != 1 || skipped != 2 {
		t.Errorf("Wrong counts. applied: %d, skipped: %d", applied, skipped)
	}
}

// AC3: the preview and the real dial go through the same BuildDialSpec, so for the same provider and
// destination they produce the same request URI and the same headers.
func Test_DialPreview_matches_realDial(t *testing.T) {
	providerID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	routeID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a2")
	provider := &rmprovider.Provider{
		ID:          providerID,
		Hostname:    "carrier.example.com",
		TechPrefix:  "00#",
		TechHeaders: map[string]string{"X-A": "1", "X-B": "2", "VB-CALL-ID": "evil"},
		Codecs:      "PCMU",
	}
	const dest = "+821000000001"

	// preview
	hp, mp := newCov2bHandler(t)
	ctx := context.Background()
	mp.req.EXPECT().RouteV1ProviderGet(ctx, providerID).Return(provider, nil)
	preview, err := hp.DialPreview(ctx, providerID, dest)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// real dial
	hr, mr := newCov2bHandler(t)
	c := &call.Call{
		Identity:    commonidentity.Identity{ID: uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a3")},
		ChannelID:   "5d1c8a3e-0000-4000-8000-0000000000a4",
		Source:      commonaddress.Address{Type: commonaddress.TypeTel, Target: "+14150000100"},
		Destination: commonaddress.Address{Type: commonaddress.TypeTel, Target: dest},
		DialrouteID: routeID,
		Dialroutes:  []rmroute.Route{{ID: routeID, ProviderID: providerID}},
	}
	mr.req.EXPECT().RouteV1ProviderGet(ctx, providerID).Return(provider, nil)
	var gotURI string
	var gotVars map[string]string
	mr.channel.EXPECT().StartChannel(ctx, requesthandler.AsteriskIDCall, c.ChannelID, gomock.Any(), gomock.Any(), "", "", "", gomock.Any()).
		DoAndReturn(func(_ context.Context, _, _, _, endpoint, _, _, _ string, vars map[string]string) (*channel.Channel, error) {
			gotURI, gotVars = endpoint, vars
			return &channel.Channel{}, nil
		})
	if err := hr.createChannelOutgoing(ctx, c); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	if gotURI != preview.DialString {
		t.Errorf("Wrong dial string. preview: %s, real: %s", preview.DialString, gotURI)
	}
	for _, hd := range preview.Headers {
		if gotVars["PJSIP_HEADER(add,"+hd.Name+")"] != hd.Value {
			t.Errorf("Header %s differs. preview: %s, real: %s", hd.Name, hd.Value, gotVars["PJSIP_HEADER(add,"+hd.Name+")"])
		}
	}
	if _, ok := gotVars["PJSIP_HEADER(add,VB-CALL-ID)"]; ok {
		t.Errorf("A refused header was sent on the real dial.")
	}
	if len(preview.SkippedHeaders) != 1 || preview.SkippedHeaders[0] != "VB-CALL-ID" {
		t.Errorf("Wrong skipped headers: %v", preview.SkippedHeaders)
	}
	if preview.CodecHeader == nil || gotVars["PJSIP_HEADER(add,"+preview.CodecHeader.Name+")"] != preview.CodecHeader.Value {
		t.Errorf("Codec header differs. preview: %v, real: %v", preview.CodecHeader, gotVars)
	}
}

func Test_DialPreview_errors(t *testing.T) {
	providerID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000b1")

	t.Run("provider not found", func(t *testing.T) {
		h, m := newCov2bHandler(t)
		ctx := context.Background()
		m.req.EXPECT().RouteV1ProviderGet(ctx, providerID).Return(nil, requesthandler.ErrNotFound)
		if _, err := h.DialPreview(ctx, providerID, "+1"); err == nil {
			t.Fatalf("expected an error")
		}
	})

	t.Run("other error", func(t *testing.T) {
		h, m := newCov2bHandler(t)
		ctx := context.Background()
		m.req.EXPECT().RouteV1ProviderGet(ctx, providerID).Return(nil, fmt.Errorf("boom"))
		if _, err := h.DialPreview(ctx, providerID, "+1"); err == nil {
			t.Fatalf("expected an error")
		}
	})
}
