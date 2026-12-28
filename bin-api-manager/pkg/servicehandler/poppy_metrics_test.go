package servicehandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/cachehandler"
	"monorepo/bin-api-manager/pkg/poppymetrics/metricstest"
	cerrors "monorepo/bin-common-handler/models/errors"
	pmsignin "monorepo/bin-poppy-manager/models/signin"

	"go.uber.org/mock/gomock"
)

// faultyCache is the real cache with chosen failures.
type faultyCache struct {
	cachehandler.CacheHandler
	refused    int
	reserveErr error
	swapErr    func() error
	flowRead   func()
}

func (c *faultyCache) PoppyFlowGet(ctx context.Context, key string) (*poppy.Flow, error) {
	res, err := c.CacheHandler.PoppyFlowGet(ctx, key)
	if c.flowRead != nil {
		c.flowRead()
	}

	return res, err
}

func (c *faultyCache) PoppyLimitReserve(ctx context.Context, limits []poppy.Limit) (int, time.Duration, error) {
	if c.reserveErr != nil {
		return -1, 0, c.reserveErr
	}
	if c.refused >= 0 && len(limits) > 1 {
		return c.refused, time.Minute, nil
	}

	return c.CacheHandler.PoppyLimitReserve(ctx, limits)
}

func (c *faultyCache) PoppyFlowSwap(ctx context.Context, key string, flow *poppy.Flow) (bool, error) {
	if c.swapErr != nil {
		if err := c.swapErr(); err != nil {
			return false, err
		}
	}

	return c.CacheHandler.PoppyFlowSwap(ctx, key, flow)
}

func (f *siFixture) faulty() *faultyCache {
	c := &faultyCache{CacheHandler: f.h.cacheHandler, refused: -1}
	f.h.cacheHandler = c

	return c
}

func smsDelta(t *testing.T, result string) func() float64 {
	return metricstest.Delta(t, "api_manager_poppy_sms_send_total", map[string]string{"result": result})
}

func limitDelta(t *testing.T, limit string) func() float64 {
	return metricstest.Delta(t, "api_manager_poppy_sms_limit_total", map[string]string{"limit": limit})
}

func signInDelta(t *testing.T, mode string, result string) func() float64 {
	return metricstest.Delta(t, "api_manager_poppy_sign_in_total", map[string]string{"mode": mode, "result": result})
}

func flowDelta(t *testing.T, mode string) func() float64 {
	return metricstest.Delta(t, "api_manager_poppy_sign_in_flow_total", map[string]string{"mode": mode})
}

func expect(t *testing.T, name string, delta func() float64, want float64) {
	t.Helper()
	if got := delta(); got != want {
		t.Errorf("Wrong match. %s: expect: %v, got: %v", name, want, got)
	}
}

func Test_PoppyMetrics_smsSend(t *testing.T) {
	t.Run("sent, once for a double click", func(t *testing.T) {
		f := newSIFixture(t)
		sent, flows := smsDelta(t, "sent"), flowDelta(t, "direct")
		start := f.start()
		f.screen(f.step(start, poppy.ActionSend, siPhone), poppy.ScreenCode)
		f.screen(f.step(start, poppy.ActionSend, siPhone), poppy.ScreenCode)
		expect(t, "sent", sent, 1)
		expect(t, "flows", flows, 1)
	})

	t.Run("sent although the flow could not be stored", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.start()
		c := f.faulty()
		c.swapErr = func() error {
			if f.sent() > 0 {
				return errors.New("down")
			}
			return nil
		}
		sent := smsDelta(t, "sent")
		f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenTryAgain)
		expect(t, "sent", sent, 1)
	})

	t.Run("refused number", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.start()
		f.sendErr = cerrors.PermissionDenied("message-manager", poppyDestinationReasons[0], "no")
		refused, failed := smsDelta(t, "refused_number"), smsDelta(t, "failed")
		f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenPhone)
		expect(t, "refused_number", refused, 1)
		expect(t, "failed", failed, 0)
	})

	t.Run("failed", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.start()
		f.sendErr = errors.New("timeout")
		failed, sent := smsDelta(t, "failed"), smsDelta(t, "sent")
		f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenCantSend)
		expect(t, "failed", failed, 1)
		expect(t, "sent", sent, 0)
	})

	t.Run("the limits can not be counted", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.start()
		f.faulty().reserveErr = errors.New("down")
		unavailable := smsDelta(t, "limit_unavailable")
		f.screen(f.step(page, poppy.ActionSend, siPhone), poppy.ScreenCantSend)
		expect(t, "limit_unavailable", unavailable, 1)
		if f.sent() != 0 {
			t.Errorf("Wrong match. sent: %d", f.sent())
		}
	})
}

func Test_PoppyMetrics_smsLimit(t *testing.T) {
	for index, limit := range map[int]string{
		poppyLimitResend:      "resend",
		poppyLimitPhoneHour:   "phone_hour",
		poppyLimitPhoneDay:    "phone_day",
		poppyLimitAddressHour: "address_hour",
		poppyLimitAddressDay:  "address_day",
		poppyLimitConfigDay:   "config_day",
	} {
		t.Run(limit, func(t *testing.T) {
			f := newSIFixture(t)
			page := f.start()
			f.faulty().refused = index
			delta := limitDelta(t, limit)
			f.step(page, poppy.ActionSend, siPhone)
			expect(t, limit, delta, 1)
		})
	}

	t.Run("flow", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.toCode()
		for range poppyCodesPerFlow - 1 {
			f.advance(31 * time.Second)
			f.screen(f.step(page, poppy.ActionResend, ""), poppy.ScreenCode)
		}
		delta := limitDelta(t, "flow")
		f.advance(31 * time.Second)
		f.step(page, poppy.ActionResend, "")
		expect(t, "flow", delta, 1)
	})
}

func Test_PoppyMetrics_signInDirect(t *testing.T) {
	approve := func(f *siFixture) *poppy.Page {
		page := f.step(f.toCode(), poppy.ActionVerify, f.lastCode())
		f.screen(page, poppy.ScreenApprove)
		return page
	}
	expectCode := func(f *siFixture, res *pmsignin.IssuedCode, err error) {
		f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), f.poppy.ID, siClient, siPhone, "",
			gomock.Any(), siRedirect, siChallenge).Return(res, err)
	}

	t.Run("approved, once", func(t *testing.T) {
		f := newSIFixture(t)
		page := approve(f)
		expectCode(f, &pmsignin.IssuedCode{Code: "auth-code"}, nil)
		approved := signInDelta(t, "direct", "approved")
		f.screen(f.step(page, poppy.ActionApprove, ""), poppy.ScreenDone)
		f.screen(f.step(page, poppy.ActionApprove, ""), poppy.ScreenDone)
		expect(t, "approved", approved, 1)
	})

	t.Run("failed", func(t *testing.T) {
		f := newSIFixture(t)
		page := approve(f)
		expectCode(f, nil, errors.New("timeout"))
		failed, approved := signInDelta(t, "direct", "failed"), signInDelta(t, "direct", "approved")
		f.step(page, poppy.ActionApprove, "")
		expect(t, "failed", failed, 1)
		expect(t, "approved", approved, 0)
	})

	t.Run("declined, once", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.toCode()
		declined := signInDelta(t, "direct", "declined")
		f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
		f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
		expect(t, "declined", declined, 1)
	})

	t.Run("an approval the flow could not record is neither", func(t *testing.T) {
		f := newSIFixture(t)
		page := approve(f)
		created := false
		f.req.EXPECT().PoppyV1PoppyAuthorizationCodeCreate(gomock.Any(), f.poppy.ID, siClient, siPhone, "",
			gomock.Any(), siRedirect, siChallenge).DoAndReturn(func(context.Context, any, string, string, string, []string, string, string) (*pmsignin.IssuedCode, error) {
			created = true
			return &pmsignin.IssuedCode{Code: "auth-code"}, nil
		})
		f.faulty().swapErr = func() error {
			if created {
				return errors.New("down")
			}
			return nil
		}
		approved, failed := signInDelta(t, "direct", "approved"), signInDelta(t, "direct", "failed")
		f.screen(f.step(page, poppy.ActionApprove, ""), poppy.ScreenTryAgain)
		expect(t, "approved", approved, 0)
		expect(t, "failed", failed, 0)
	})
}

func Test_PoppyMetrics_signInDevice(t *testing.T) {
	notFound := cerrors.NotFound("poppy-manager", "POPPY_USER_CODE_NOT_FOUND", "no")
	deny := func(f *siFixture, err error) {
		var res *pmsignin.DeviceRequest
		if err == nil {
			res = &pmsignin.DeviceRequest{}
		}
		f.req.EXPECT().PoppyV1PoppyDeviceCodeDeny(gomock.Any(), f.poppy.ID, siUserCode).Return(res, err)
	}
	lookup := func(f *siFixture, status pmsignin.DeviceCodeStatus, err error) {
		var res *pmsignin.DeviceRequest
		if err == nil {
			res = f.pending()
			res.Status = status
		}
		f.req.EXPECT().PoppyV1PoppyDeviceCodeLookup(gomock.Any(), f.poppy.ID, siUserCode).Return(res, err)
	}
	// unanswered is a flow whose approval got no answer
	unanswered := func(f *siFixture) *poppy.Page {
		page := f.toDeviceCode()
		f.expectApprove(nil, errors.New("timeout"))
		f.step(page, poppy.ActionVerify, f.lastCode())
		return page
	}

	t.Run("flow and approved", func(t *testing.T) {
		f := newSIFixture(t)
		flows, approved := flowDelta(t, "device"), signInDelta(t, "device", "approved")
		page := f.toDeviceCode()
		f.expectApprove(&pmsignin.DeviceRequest{}, nil)
		f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDone)
		expect(t, "flows", flows, 1)
		expect(t, "approved", approved, 1)
	})

	t.Run("an approval without an answer is failed", func(t *testing.T) {
		f := newSIFixture(t)
		failed, approved := signInDelta(t, "device", "failed"), signInDelta(t, "device", "approved")
		unanswered(f)
		expect(t, "failed", failed, 1)
		expect(t, "approved", approved, 0)
	})

	t.Run("the recorded approval is found later", func(t *testing.T) {
		f := newSIFixture(t)
		page := unanswered(f)
		f.expectApprove(nil, notFound)
		lookup(f, pmsignin.DeviceCodeStatusApproved, nil)
		approved, failed := signInDelta(t, "device", "approved"), signInDelta(t, "device", "failed")
		f.screen(f.step(page, poppy.ActionVerify, f.lastCode()), poppy.ScreenDone)
		expect(t, "approved", approved, 1)
		expect(t, "failed", failed, 0)
	})

	t.Run("the lookup of an approval gets no answer", func(t *testing.T) {
		f := newSIFixture(t)
		page := unanswered(f)
		f.expectApprove(nil, notFound)
		lookup(f, "", errors.New("timeout"))
		failed := signInDelta(t, "device", "failed")
		f.step(page, poppy.ActionVerify, f.lastCode())
		expect(t, "failed", failed, 1)
	})

	t.Run("the lookup of a decline gets no answer", func(t *testing.T) {
		f := newSIFixture(t)
		page := unanswered(f)
		deny(f, notFound)
		lookup(f, "", errors.New("timeout"))
		failed, declined := signInDelta(t, "device", "failed"), signInDelta(t, "device", "declined")
		f.step(page, poppy.ActionDecline, "")
		expect(t, "failed", failed, 1)
		expect(t, "declined", declined, 0)
	})

	t.Run("declined and failed decline", func(t *testing.T) {
		f := newSIFixture(t)
		page := f.toDeviceCode()
		failed, declined := signInDelta(t, "device", "failed"), signInDelta(t, "device", "declined")
		deny(f, errors.New("timeout"))
		f.step(page, poppy.ActionDecline, "")
		expect(t, "failed", failed, 1)
		expect(t, "declined", declined, 0)
		deny(f, nil)
		f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
		f.screen(f.step(page, poppy.ActionDecline, ""), poppy.ScreenDeclined)
		expect(t, "declined", declined, 1)
		expect(t, "failed", failed, 1)
	})
}

func Test_PoppyMetrics_streams(t *testing.T) {
	open := metricstest.Delta(t, "api_manager_poppy_event_streams_open", map[string]string{})
	limit := metricstest.Delta(t, "api_manager_poppy_event_stream_rejected_total", map[string]string{"reason": "limit"})
	stopping := metricstest.Delta(t, "api_manager_poppy_event_stream_rejected_total", map[string]string{"reason": "stopping"})

	r := &poppyStreams{}
	s := poppyStreamSettings{limit: 1}.withDefaults()
	_, release, err := r.acquire(s, "client", testConversationID)
	if err != nil {
		t.Fatalf("Wrong match. err: %v", err)
	}
	expect(t, "open", open, 1)

	if _, _, err := r.acquire(s, "client", testConversationID); !errors.Is(err, poppy.ErrStreamLimit) {
		t.Errorf("Wrong match. err: %v", err)
	}
	expect(t, "limit", limit, 1)
	expect(t, "open", open, 1)

	release()
	expect(t, "open", open, 0)

	r.shutdown(context.Background())
	if _, _, err := r.acquire(s, "client", testConversationID); !errors.Is(err, poppy.ErrStreamStopping) {
		t.Errorf("Wrong match. err: %v", err)
	}
	expect(t, "stopping", stopping, 1)
}
