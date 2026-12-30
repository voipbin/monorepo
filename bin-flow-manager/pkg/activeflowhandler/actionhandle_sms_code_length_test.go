package activeflowhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	mmmessage "monorepo/bin-message-manager/models/message"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/dbhandler"
	"monorepo/bin-flow-manager/pkg/logredact"
	"monorepo/bin-flow-manager/pkg/variablehandler"
)

// smsTestCodeOf returns a code of the given length that is not any other text of these tests.
func smsTestCodeOf(length int) string {
	return "7135924680"[:length]
}

// smsTestRandBytes returns the bytes that crypto/rand.Int reads to draw the given value below 10^length: the
// number of bytes of the limit, the value big-endian.
func smsTestRandBytes(length int, value int64) []byte {
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(length)), nil)
	size := (limit.BitLen() + 7) / 8

	return new(big.Int).SetInt64(value).FillBytes(make([]byte, size))
}

// smsTestFixedRandBytes makes the code generator read the given bytes (and the same bytes again for a later draw).
func smsTestFixedRandBytes(t *testing.T, b []byte) {
	t.Helper()

	oldRand, oldNow := smsCodeRandReader, smsCodeNow
	smsCodeRandReader = bytes.NewReader(bytes.Repeat(b, 8))
	smsCodeNow = func() time.Time { return smsTestNow }
	t.Cleanup(func() {
		smsCodeRandReader, smsCodeNow = oldRand, oldNow
	})
}

func Test_smsCodeGenerate_lengths(t *testing.T) {
	tests := []struct {
		name   string
		length int
		value  int64
		expect string
	}{
		{"4 digits", 4, 7135, "7135"},
		{"4 digits, leading zeros", 4, 42, "0042"},
		{"4 digits, zero", 4, 0, "0000"},
		{"4 digits, the largest", 4, 9999, "9999"},
		{"5 digits, leading zero", 5, 4999, "04999"},
		{"6 digits", 6, 123456, "123456"},
		{"6 digits, leading zeros", 6, 42, "000042"},
		{"7 digits, leading zeros", 7, 5, "0000005"},
		{"8 digits", 8, 71359246, "71359246"},
		{"8 digits, leading zeros", 8, 7, "00000007"},
		{"8 digits, the largest", 8, 99999999, "99999999"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			smsTestFixedRandBytes(t, smsTestRandBytes(tt.length, tt.value))

			got, err := smsCodeGenerate(tt.length)
			if err != nil || got != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %q, %v", tt.expect, got, err)
			}
		})
	}
}

// A draw that is at or above the limit is thrown away and the next one is used, so every code of the length has the
// same chance (no modulo bias).
func Test_smsCodeGenerate_rejectionSampling(t *testing.T) {
	// 4 digits: 2 bytes, the top 2 bits are masked. 0x3FFF = 16383 is not below 10000 and is thrown away.
	smsTestFixedRandBytes(t, []byte{0x3F, 0xFF})
	old := smsCodeRandReader
	t.Cleanup(func() { smsCodeRandReader = old })
	smsCodeRandReader = bytes.NewReader(append([]byte{0x3F, 0xFF, 0x27, 0x10}, smsTestRandBytes(4, 42)...)) // 16383, 10000, 42

	got, err := smsCodeGenerate(4)
	if err != nil || got != "0042" {
		t.Errorf("Wrong match. expect: 0042, got: %q, %v", got, err)
	}
}

func Test_smsCodeGenerate_outOfRange(t *testing.T) {
	smsTestFixedRandBytes(t, []byte{0x01, 0xE2, 0x40})

	for _, length := range []int{-1, 0, 3, 9, 100} {
		if got, err := smsCodeGenerate(length); err == nil {
			t.Errorf("Wrong match. length: %d, expect: error, got: %q", length, got)
		}
	}
}

func Test_smsCodeGenerate_production_lengths(t *testing.T) {
	for length := verification.CodeLengthMin; length <= verification.CodeLengthMax; length++ {
		for i := 0; i < 200; i++ {
			got, err := smsCodeGenerate(length)
			if err != nil || len(got) != length || !smsCodeCodeRegex.MatchString(got) {
				t.Fatalf("Wrong match. length: %d, got: %q, %v", length, got, err)
			}
		}
	}
}

// The option decides the length of the code that is reserved and sent. A value that the validation of the flow did not
// see is refused first: nothing is generated, reserved or sent.
func Test_actionHandleSMSCodeIssue_codeLength(t *testing.T) {
	tests := []struct {
		name         string
		option       map[string]any
		expectLength int    // 0: the issue is refused
		expectReason string // when refused
	}{
		{"omitted is 6", map[string]any{"phone_number": "+15550100001"}, 6, ""},
		{"0 is 6", map[string]any{"phone_number": "+15550100001", "code_length": float64(0)}, 6, ""},
		{"null is 6", map[string]any{"phone_number": "+15550100001", "code_length": nil}, 6, ""},
		{"4", map[string]any{"phone_number": "+15550100001", "code_length": float64(4)}, 4, ""},
		{"5", map[string]any{"phone_number": "+15550100001", "code_length": float64(5)}, 5, ""},
		{"6", map[string]any{"phone_number": "+15550100001", "code_length": float64(6)}, 6, ""},
		{"7", map[string]any{"phone_number": "+15550100001", "code_length": float64(7)}, 7, ""},
		{"8", map[string]any{"phone_number": "+15550100001", "code_length": float64(8)}, 8, ""},
		{"8 as int", map[string]any{"phone_number": "+15550100001", "code_length": 8}, 8, ""},

		{"3 is refused", map[string]any{"phone_number": "+15550100001", "code_length": float64(3)}, 0, "invalid_code_length"},
		{"9 is refused", map[string]any{"phone_number": "+15550100001", "code_length": float64(9)}, 0, "invalid_code_length"},
		{"negative is refused", map[string]any{"phone_number": "+15550100001", "code_length": float64(-6)}, 0, "invalid_code_length"},
		{"a fraction is refused", map[string]any{"phone_number": "+15550100001", "code_length": 6.5}, 0, "invalid_code_length"},
		{"a string is refused", map[string]any{"phone_number": "+15550100001", "code_length": "6"}, 0, "invalid_code_length"},
		{"a template that was not substituted is refused", map[string]any{"phone_number": "+15550100001", "code_length": "${n}"}, 0, "invalid_code_length"},
		{"a bool is refused", map[string]any{"phone_number": "+15550100001", "code_length": true}, 0, "invalid_code_length"},
		{"a bad length is reported before a bad number", map[string]any{"phone_number": "not a number", "code_length": float64(9)}, 0, "invalid_code_length"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.expectLength > 0 {
				smsTestFixedRandBytes(t, smsTestRandBytes(tt.expectLength, 42))
			} else {
				smsTestFixedRand(t)
			}
			m := smsTestSetup(t)
			ctx := context.Background()
			af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, tt.option)

			if tt.expectLength == 0 {
				// no conversation lookup, no reserve, no send, no state read: the mock fails on any other call.
				m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
					verification.VariableIssueResult: "failed",
					verification.VariableIssueReason: tt.expectReason,
					verification.VariableSenderNote:  "",
				}).Return(nil)

				m.h.actionHandleSMSCodeIssue(ctx, af)
				return
			}

			wantCode := fmt.Sprintf("%0*d", tt.expectLength, 42)
			m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
			m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
				if p.Code != wantCode {
					t.Errorf("Wrong match. expect: %s, got: %s", wantCode, p.Code)
				}
				return &verification.Reserved{Result: verification.ReserveOK}, nil
			})
			m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), wantCode).Return(&mmmessage.Message{}, nil)
			m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)

			m.h.actionHandleSMSCodeIssue(ctx, af)
		})
	}
}

// The limit of the sent text is the same for every code length: without the placeholder the code and one space are
// added, so the text fails from 300 - length; with the placeholder (14 characters) it fails when the replaced text is
// over 300.
func Test_actionHandleSMSCodeIssue_lengthByCodeLength(t *testing.T) {
	for _, length := range []int{4, 6, 8} {
		tests := []struct {
			name       string
			message    string
			expectSent bool
		}{
			{"no placeholder, the last that fits", strings.Repeat("a", 299-length), true},
			{"no placeholder, one too long", strings.Repeat("a", 300-length), false},
			{"trailing white space is removed before the code", strings.Repeat("a", 299-length) + "   ", true},
			{"the placeholder, the last that fits", strings.Repeat("a", 300-length) + "${verify.code}", true},
			{"the placeholder, one too long", strings.Repeat("a", 301-length) + "${verify.code}", false},
			{"two placeholders", strings.Repeat("a", 300-2*length) + "${verify.code}${verify.code}", true},
			{"an emoji is two units", strings.Repeat("😀", (299-length)/2) + "${verify.code}", true},
			{"an emoji is two units, too long", strings.Repeat("😀", (300-length)/2+1) + "${verify.code}", false},
		}

		for _, tt := range tests {
			t.Run(fmt.Sprintf("%d digits, %s", length, tt.name), func(t *testing.T) {
				smsTestFixedRandBytes(t, smsTestRandBytes(length, 42))
				m := smsTestSetup(t)
				ctx := context.Background()
				af := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
					"phone_number": "+15550100001",
					"code_length":  float64(length),
					"message":      tt.message,
				})

				m.req.EXPECT().ConversationV1ConversationGet(ctx, smsTestConversationID).Return(smsTestConversation(), nil)
				if tt.expectSent {
					m.db.EXPECT().VerificationReserve(ctx, gomock.Any()).Return(&verification.Reserved{Result: verification.ReserveOK}, nil)
					m.req.EXPECT().MessageV1MessageSendRedacted(ctx, uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
						func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
							if n := smsCodeBodyLength(text); n > verification.MessageMaxLength {
								t.Errorf("Wrong match. expect: at most %d, got: %d", verification.MessageMaxLength, n)
							}
							return &mmmessage.Message{}, nil
						})
					m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, gomock.Any()).Return(nil)
				} else {
					m.vr.EXPECT().SetVariable(ctx, smsTestActiveflowID, map[string]string{
						verification.VariableIssueResult: "failed",
						verification.VariableIssueReason: "message_too_long",
						verification.VariableSenderNote:  "",
					}).Return(nil)
				}

				m.h.actionHandleSMSCodeIssue(ctx, af)
			})
		}
	}
}

// The code of every length stays in the handler: the logs (debug level, the hook of the service), the option of the
// saved activeflow, the variables and the event that the webhook sends do not have the issued code, the code that the
// visitor entered, or a text of another length. The paths are the issue, a right code, a wrong code of the same length
// (mismatch) and a code of another length (invalid_format).
func Test_smsCode_lengths_codeStaysInTheHandler(t *testing.T) {
	for length := verification.CodeLengthMin; length <= verification.CodeLengthMax; length++ {
		t.Run(fmt.Sprintf("%d digits", length), func(t *testing.T) {
			issued := smsTestCodeOf(length)
			wrong := fmt.Sprintf("%0*d", length, 1357911%pow10(length))
			if wrong == issued {
				t.Fatalf("test data collision")
			}
			otherLen := fmt.Sprintf("%0*d", (length%5)+4, 2468024%pow10((length%5)+4))
			secrets := []string{issued, wrong, otherLen}

			std := logrus.StandardLogger()
			oldHooks := std.ReplaceHooks(make(logrus.LevelHooks))
			oldLevel, oldOut, oldFormatter := std.GetLevel(), std.Out, std.Formatter
			logs := &bytes.Buffer{}
			std.SetOutput(logs)
			std.SetLevel(logrus.DebugLevel)
			std.SetFormatter(&logrus.JSONFormatter{})
			std.AddHook(logredact.New())
			logredact.Reset()
			t.Cleanup(func() {
				std.ReplaceHooks(oldHooks)
				std.SetOutput(oldOut)
				std.SetLevel(oldLevel)
				std.SetFormatter(oldFormatter)
				logredact.Reset()
			})

			smsTestFixedRandBytes(t, smsTestRandBytes(length, mustAtoi(t, issued)))

			mc := gomock.NewController(t)
			defer mc.Finish()
			db := dbhandler.NewMockDBHandler(mc)
			req := requesthandler.NewMockRequestHandler(mc)
			vr := variablehandler.NewVariableHandler(db, req)
			h := &activeflowHandler{db: db, reqHandler: req, variableHandler: vr}
			ctx := context.Background()

			stored := &variable.Variable{ID: smsTestActiveflowID, Variables: map[string]string{
				"voipbin.conversation_message.text": "+15550100001",
				"other_variable":                    "other-value-stays",
			}}
			var setVars []map[string]string
			db.EXPECT().VariableGet(gomock.Any(), smsTestActiveflowID).DoAndReturn(func(context.Context, uuid.UUID) (*variable.Variable, error) {
				cp := &variable.Variable{ID: stored.ID, Variables: map[string]string{}}
				for k, v := range stored.Variables {
					cp.Variables[k] = v
				}
				return cp, nil
			}).AnyTimes()
			db.EXPECT().VariableUpdate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *variable.Variable) error {
				stored.Variables = v.Variables
				// the text of the visitor is an input of the flow, not a variable that the actions set.
				cp := map[string]string{}
				for k, val := range v.Variables {
					if k != "voipbin.conversation_message.text" {
						cp[k] = val
					}
				}
				setVars = append(setVars, cp)
				return nil
			}).AnyTimes()

			// the shared debug logs of the activeflow handler, in the shape of db.go
			emitLikeDB := func(act *action.Action) {
				v, _ := vr.Get(ctx, smsTestActiveflowID)
				vr.SubstituteOption(ctx, act.Option, v)
				logrus.WithFields(logrus.Fields{"variable": v, "action": act}).Debugf("Substituted the action option. action_id: %s", act.ID)
			}

			// 1. issue
			issueAF := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeIssue, map[string]any{
				"phone_number": "${voipbin.conversation_message.text}",
				"code_length":  float64(length),
			})
			emitLikeDB(&issueAF.CurrentAction)
			sent := ""
			req.EXPECT().ConversationV1ConversationGet(gomock.Any(), smsTestConversationID).Return(smsTestConversation(), nil)
			db.EXPECT().VerificationReserve(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, p *verification.ReserveParams) (*verification.Reserved, error) {
				if p.Code != issued {
					t.Errorf("Wrong match. expect: %s, got: %s", issued, p.Code)
				}
				return &verification.Reserved{Result: verification.ReserveOK}, nil
			})
			req.EXPECT().MessageV1MessageSendRedacted(gomock.Any(), uuid.Nil, smsTestCustomerID, nil, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *commonaddress.Address, _ []commonaddress.Address, text string) (*mmmessage.Message, error) {
					sent = text
					return &mmmessage.Message{}, nil
				})
			h.actionHandleSMSCodeIssue(ctx, issueAF)
			if sent != issued {
				t.Errorf("Wrong match. expect: %s, got: %s", issued, sent)
			}

			// 2. a wrong code of the same length, a text of another length, the right code
			for _, step := range []struct {
				text   string
				result *verification.Verified
			}{
				{wrong, &verification.Verified{Result: verification.ResultMismatch, RemainingAttempts: 2}},
				{otherLen, &verification.Verified{Result: verification.ResultInvalidFormat, RemainingAttempts: 2}},
				{issued, &verification.Verified{Result: verification.ResultSuccess, PhoneNumber: "+15550100001", ExpireAt: smsTestNow}},
			} {
				stored.Variables["voipbin.conversation_message.text"] = step.text
				verifyAF := smsTestActiveflow(activeflow.ReferenceTypeConversation, action.TypeSMSCodeVerify, map[string]any{"code": "${voipbin.conversation_message.text}"})
				emitLikeDB(&verifyAF.CurrentAction)
				db.EXPECT().VerificationVerify(gomock.Any(), smsTestConversationID, step.text, true, smsTestNow).Return(step.result, nil)
				h.actionHandleSMSCodeVerify(ctx, verifyAF)

			}

			// the values in free text, as the log of any other path would print them: the registered values are redacted.
			logrus.WithField("text", "sent code "+issued).Debugf("wrong try %s, other length %s", wrong, otherLen)

			// the outputs
			outputs := map[string]string{"logs": logs.String()}
			for i, v := range setVars {
				tmp, _ := json.Marshal(v)
				outputs[fmt.Sprintf("variables %d", i)] = string(tmp)
			}
			tmp, _ := json.Marshal(issueAF.CurrentAction.Option)
			outputs["issue option"] = string(tmp)
			wh, _ := json.Marshal(issueAF.ConvertWebhookMessage())
			outputs["webhook message"] = string(wh)

			if !strings.Contains(logs.String(), "Substituted the action option") {
				t.Errorf("Wrong match. expect: the debug logs are written")
			}
			for name, out := range outputs {
				for _, secret := range secrets {
					if strings.Contains(out, secret) {
						t.Errorf("Wrong match. %q is in %s: %s", secret, name, out)
					}
				}
			}
			if !strings.Contains(logs.String(), "other-value-stays") {
				t.Errorf("Wrong match. expect: other variables are logged as before")
			}
		})
	}
}

func pow10(n int) int {
	res := 1
	for i := 0; i < n; i++ {
		res *= 10
	}
	return res
}

func mustAtoi(t *testing.T, s string) int64 {
	t.Helper()
	var n int64
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		t.Fatalf("could not parse %q: %v", s, err)
	}
	return n
}
