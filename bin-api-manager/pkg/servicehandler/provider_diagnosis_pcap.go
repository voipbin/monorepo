package servicehandler

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
)

// reasons of the pcap download of a diagnosis step
const (
	reasonPcapNotApplicable = "PCAP_NOT_APPLICABLE" // the step sends no SIP packets
	reasonPcapNoSIPCallID   = "PCAP_NO_SIP_CALL_ID" // the report holds no usable SIP Call-ID of the step
	reasonPcapNoPackets     = "PCAP_NO_PACKETS"     // the capture has no packets for the step
	reasonStepRunning       = "STEP_RUNNING"
)

const (
	pcapMaxSIPCallIDs = 8                // the cap of the Call-IDs of one step (a step sends 3 OPTIONS at most)
	pcapProbeWindow   = 2 * time.Minute  // from tm_start: OPTIONS are 3 x 5 s, the INVITE probe 15 s
	pcapStepDeadline  = 60 * time.Second // the time of the whole download
)

// classic pcap file header
const (
	pcapHeaderLen  = 24
	pcapSnaplenOff = 16
	pcapLinkOff    = 20
)

// the magic numbers of the classic pcap format: the byte order and the time resolution of the file
var pcapMagics = map[uint32]binary.ByteOrder{
	0xa1b2c3d4: binary.BigEndian,    // microseconds, written in big endian
	0xd4c3b2a1: binary.LittleEndian, // microseconds, written in little endian (as read in big endian)
	0xa1b23c4d: binary.BigEndian,    // nanoseconds, big endian
	0x4d3cb2a1: binary.LittleEndian, // nanoseconds, little endian
}

var regProbeSIPCallID = regexp.MustCompile(`^vprobe-[0-9a-f]{32}$`)

// pcapSource is where the packets of a step are looked up.
type pcapSource struct {
	sipCallIDs []string
	from       time.Time
	to         time.Time
	callID     uuid.UUID // a call of the platform; its SIP Call-ID is read when it is set
}

// ProviderDiagnosisStepPcapGet returns the pcap file of the SIP packets of one step of a diagnosis.
//
// The SIP Call-IDs come only from the stored report, never from the request. A step without packets is
// an error with a reason, never an empty file.
func (h *serviceHandler) ProviderDiagnosisStepPcapGet(ctx context.Context, a *auth.AuthIdentity, providerID uuid.UUID, diagnosisID uuid.UUID, stepID string) ([]byte, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "ProviderDiagnosisStepPcapGet",
		"customer_id":  a.CustomerID,
		"provider_id":  providerID,
		"diagnosis_id": diagnosisID,
		"step_id":      stepID,
	})

	if err := h.checkDiagnosisAccess(ctx, a); err != nil {
		return nil, err
	}
	if _, err := h.diagnosisProviderGet(ctx, providerID); err != nil {
		return nil, err
	}

	diag, err := h.reqHandler.RouteV1ProviderDiagnosisGet(ctx, providerID, diagnosisID)
	if err != nil {
		return nil, err
	}
	if diag.ProviderID != providerID {
		return nil, fmt.Errorf("%w: diagnosis not found", serviceerrors.ErrNotFound)
	}

	step := diagnosisStepByID(diag, stepID)
	if step == nil {
		return nil, fmt.Errorf("%w: step not found", serviceerrors.ErrNotFound)
	}
	if !stepHasPackets(stepID) {
		return nil, cerrors.NotFound(commonoutline.ServiceNameAPIManager, reasonPcapNotApplicable, "The step does not send SIP packets, so it has no pcap.")
	}
	if step.Status == rmdiagnosis.StepStatusRunning {
		return nil, cerrors.FailedPrecondition(commonoutline.ServiceNameAPIManager, reasonStepRunning, "The step is still running. Download the pcap when it has finished.")
	}

	ctx, cancel := context.WithTimeout(ctx, pcapStepDeadline)
	defer cancel()

	src, err := h.diagnosisPcapSource(ctx, log, diag, step)
	if err != nil {
		return nil, err
	}

	files := [][]byte{}
	for _, id := range src.sipCallIDs {
		// the call id argument is not used by timeline-manager for the lookup
		data, errGet := h.reqHandler.TimelineV1SIPPcapGet(ctx, src.callID, id, src.from.UTC().Format(time.RFC3339), src.to.UTC().Format(time.RFC3339))
		if errGet != nil {
			log.Errorf("Could not get the pcap. err: %v", errGet)
			return nil, fmt.Errorf("%w: upstream service unavailable", serviceerrors.ErrServiceUnavailable)
		}

		empty, errCheck := pcapIsEmpty(data)
		if errCheck != nil {
			log.Errorf("The pcap is not valid. err: %v", errCheck)
			return nil, fmt.Errorf("%w: the pcap is not valid", serviceerrors.ErrServiceUnavailable)
		}
		if empty {
			continue
		}
		files = append(files, data)
	}

	if len(files) == 0 {
		return nil, cerrors.NotFound(commonoutline.ServiceNameAPIManager, reasonPcapNoPackets, "The capture has no packets for this step. They may not be collected yet, not stored, or past the retention period.")
	}

	res, err := pcapConcat(files)
	if err != nil {
		log.Errorf("Could not merge the pcap files. err: %v", err)
		return nil, fmt.Errorf("%w: could not merge the pcap files", serviceerrors.ErrServiceUnavailable)
	}

	return res, nil
}

// diagnosisPcapSource finds the SIP Call-IDs and the time window of the step from the stored report.
func (h *serviceHandler) diagnosisPcapSource(ctx context.Context, log *logrus.Entry, diag *rmdiagnosis.Diagnosis, step *rmdiagnosis.Step) (*pcapSource, error) {
	noID := cerrors.NotFound(commonoutline.ServiceNameAPIManager, reasonPcapNoSIPCallID, "The report holds no SIP Call-ID for this step. Nothing was sent, or the inbound call did not arrive.")

	switch step.ID {
	case rmdiagnosis.StepSignalOptions, rmdiagnosis.StepInviteProbeResult:
		ids, ok := probeSIPCallIDs(step.Evidence[rmdiagnosis.EvSIPCallIDs])
		if !ok || len(ids) == 0 || step.TMStart == nil {
			log.WithField("count", len(ids)).Info("The step has no usable SIP Call-ID.")
			return nil, noID
		}

		return &pcapSource{sipCallIDs: ids, from: *step.TMStart, to: step.TMStart.Add(pcapProbeWindow)}, nil

	case rmdiagnosis.StepInboundObserve, rmdiagnosis.StepRealCallConnect, rmdiagnosis.StepRealCallDTMF, rmdiagnosis.StepRealCallMedia:
		callID := uuid.Nil
		if step.ID == rmdiagnosis.StepInboundObserve {
			callID = evidenceUUID(step.Evidence[rmdiagnosis.EvCallID])
		} else if connect := diagnosisStepByID(diag, rmdiagnosis.StepRealCallConnect); connect != nil {
			// dtmf and media are judged on the same call as connect, which holds its id
			callID = evidenceUUID(connect.Evidence[rmdiagnosis.EvCallID])
		}
		if callID == uuid.Nil {
			log.Info("The step has no call id.")
			return nil, noID
		}

		return h.diagnosisCallPcapSource(ctx, log, callID, noID)
	}

	return nil, cerrors.NotFound(commonoutline.ServiceNameAPIManager, reasonPcapNotApplicable, "The step does not send SIP packets, so it has no pcap.")
}

// diagnosisCallPcapSource reads the SIP Call-ID and the time of a call of the report. The platform call is read
// without an owner check: the id comes from the report and the caller is a ProjectSuperAdmin.
func (h *serviceHandler) diagnosisCallPcapSource(ctx context.Context, log *logrus.Entry, callID uuid.UUID, noID error) (*pcapSource, error) {
	unavailable := fmt.Errorf("%w: upstream service unavailable", serviceerrors.ErrServiceUnavailable)

	call, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err != nil {
		if isNotFoundError(err) {
			log.Infof("The call is gone. err: %v", err)
			return nil, noID
		}
		log.Errorf("Could not get the call. err: %v", err)
		return nil, unavailable
	}
	if call == nil || call.TMDelete != nil || call.ChannelID == "" || call.TMCreate == nil {
		log.Info("The call has no channel or is deleted.")
		return nil, noID
	}

	ch, err := h.reqHandler.CallV1ChannelGet(ctx, call.ChannelID)
	if err != nil {
		if isNotFoundError(err) {
			log.Infof("The channel is gone. err: %v", err)
			return nil, noID
		}
		log.Errorf("Could not get the channel. err: %v", err)
		return nil, unavailable
	}
	if ch == nil || ch.SIPCallID == "" {
		log.Info("The channel has no SIP Call-ID.")
		return nil, noID
	}

	// like the pcap of a call: from its creation to its hangup, else its last update, else now
	to := call.TMHangup
	if to == nil {
		to = call.TMUpdate
	}
	if to == nil {
		now := time.Now()
		to = &now
	}

	return &pcapSource{sipCallIDs: []string{ch.SIPCallID}, from: *call.TMCreate, to: *to, callID: callID}, nil
}

// isNotFoundError is true for a not found answer of a manager, typed or bare.
func isNotFoundError(err error) bool {
	if errors.Is(err, requesthandler.ErrNotFound) {
		return true
	}

	var ve *cerrors.VoipbinError
	return errors.As(err, &ve) && ve.Status == cerrors.StatusNotFound
}

// stepHasPackets is true for the steps whose SIP packets are in the capture. It runs before the running check, so a
// step that sends no packets is always PCAP_NOT_APPLICABLE; the switch of diagnosisPcapSource needs the same list to
// read the Call-IDs, and its default branch only guards a future step added to one list and not to the other.
func stepHasPackets(stepID string) bool {
	switch stepID {
	case rmdiagnosis.StepSignalOptions, rmdiagnosis.StepInviteProbeResult, rmdiagnosis.StepInboundObserve,
		rmdiagnosis.StepRealCallConnect, rmdiagnosis.StepRealCallDTMF, rmdiagnosis.StepRealCallMedia:
		return true
	}
	return false
}

func diagnosisStepByID(d *rmdiagnosis.Diagnosis, id string) *rmdiagnosis.Step {
	for i := range d.Steps {
		if d.Steps[i].ID == id {
			return &d.Steps[i]
		}
	}
	return nil
}

// evidenceUUID returns the UUID of a string evidence value, or uuid.Nil for anything else.
func evidenceUUID(v any) uuid.UUID {
	s, ok := v.(string)
	if !ok {
		return uuid.Nil
	}
	return uuid.FromStringOrNil(s)
}

// probeSIPCallIDs reads the sip_call_ids evidence. The report comes back from route-manager as JSON, so the list
// is a []any of strings; a []string is accepted too. Any other type, a Call-ID of another form or more than
// pcapMaxSIPCallIDs entries make the whole list unusable (false).
func probeSIPCallIDs(v any) ([]string, bool) {
	var raw []string
	switch t := v.(type) {
	case nil:
		return nil, true
	case []string:
		raw = t
	case []any:
		for _, e := range t {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			raw = append(raw, s)
		}
	default:
		return nil, false
	}

	if len(raw) > pcapMaxSIPCallIDs {
		return nil, false
	}
	for _, s := range raw {
		if !regProbeSIPCallID.MatchString(s) {
			return nil, false
		}
	}

	return raw, true
}

// pcapOrder returns the byte order of a classic pcap file from its magic number.
func pcapOrder(data []byte) (binary.ByteOrder, bool) {
	if len(data) < pcapHeaderLen {
		return nil, false
	}
	order, ok := pcapMagics[binary.BigEndian.Uint32(data[:4])]
	return order, ok
}

// pcapIsEmpty classifies the answer of timeline-manager. No bytes, or a global header alone, is no packets.
// Anything shorter than a header, or with an unknown magic, is not a pcap file.
func pcapIsEmpty(data []byte) (bool, error) {
	if len(data) == 0 {
		return true, nil
	}
	if _, ok := pcapOrder(data); !ok {
		return false, fmt.Errorf("not a classic pcap file. size: %d", len(data))
	}

	return len(data) == pcapHeaderLen, nil
}

// pcapConcat joins classic pcap files (each with packets) into one file in the given order. Every file must have the
// same magic number and the same link type. The first file is kept whole, the global header of the others is
// dropped, and the snap length of the result is the largest of the files. Packets are not sorted: the caller gives
// the files in time order.
func pcapConcat(files [][]byte) ([]byte, error) {
	if len(files) == 0 {
		return nil, errors.New("no pcap file")
	}

	first := files[0]
	order, ok := pcapOrder(first)
	if !ok {
		return nil, errors.New("not a classic pcap file")
	}

	size := 0
	for _, f := range files {
		size += len(f)
	}
	res := make([]byte, 0, size)
	res = append(res, first...)

	snaplen := order.Uint32(first[pcapSnaplenOff:])
	for i, f := range files[1:] {
		if _, okNext := pcapOrder(f); !okNext {
			return nil, fmt.Errorf("file %d is not a classic pcap file", i+1)
		}
		if binary.BigEndian.Uint32(f[:4]) != binary.BigEndian.Uint32(first[:4]) {
			return nil, fmt.Errorf("file %d has another magic number", i+1)
		}
		if order.Uint32(f[pcapLinkOff:]) != order.Uint32(first[pcapLinkOff:]) {
			return nil, fmt.Errorf("file %d has another link type", i+1)
		}
		if s := order.Uint32(f[pcapSnaplenOff:]); s > snaplen {
			snaplen = s
		}
		res = append(res, f[pcapHeaderLen:]...)
	}
	order.PutUint32(res[pcapSnaplenOff:], snaplen)

	return res, nil
}
