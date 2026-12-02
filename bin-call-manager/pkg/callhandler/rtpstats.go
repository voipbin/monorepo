package callhandler

import (
	"context"
	stderrors "errors"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// RTPStats reads the packet counters of the live media of the call from RTPEngine (NG query).
//
// A call that does not exist returns the not-found error. A call whose media can not be read (no channel,
// no rtpengine address, RTPEngine did not answer or gave no statistics) returns Stats{Available: false}
// and no error: the counters are a diagnostic aid and "not available" is a valid answer.
func (h *callHandler) RTPStats(ctx context.Context, callID uuid.UUID) (*rtpstat.Stats, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "RTPStats",
		"call_id": callID,
	})

	c, err := h.Get(ctx, callID)
	if err != nil {
		return nil, err
	}

	// from_tag is the internal (Asterisk) side only for an outgoing call. For an incoming call it is the provider
	// side, so the directions would be swapped: report no statistics rather than a wrong direction.
	if c.Direction != call.DirectionOutgoing {
		log.Debugf("The call is not an outgoing call. direction: %s", c.Direction)
		return &rtpstat.Stats{}, nil
	}

	if c.ChannelID == "" {
		return &rtpstat.Stats{}, nil
	}

	cn, err := h.channelHandler.Get(ctx, c.ChannelID)
	if err != nil {
		var ve *cerrors.VoipbinError
		if stderrors.Is(err, dbhandler.ErrNotFound) || (stderrors.As(err, &ve) && ve.Reason == "CHANNEL_NOT_FOUND") {
			log.Debugf("The channel of the call was not found. channel_id: %s", c.ChannelID)
			return &rtpstat.Stats{}, nil
		}
		log.Errorf("Could not get the channel. channel_id: %s, err: %v", c.ChannelID, err)
		return nil, err
	}

	rtpengineAddress := cn.SIPData[channel.SIPDataKeyRTPEngineAddress]
	if rtpengineAddress == "" || cn.SIPCallID == "" {
		log.Debugf("No rtpengine address or SIP Call-ID on the channel.")
		return &rtpstat.Stats{}, nil
	}

	queryCommand := map[string]interface{}{
		"type":    "ng",
		"command": "query",
		"call-id": cn.SIPCallID,
	}
	queryRes, err := h.reqHandler.RTPEngineV1CommandsSend(ctx, rtpengineAddress, queryCommand)
	if err != nil {
		log.Warnf("Could not query RTPEngine. err: %v", err)
		return &rtpstat.Stats{}, nil
	}

	return extractRTPStats(queryRes, cn.SIPData["from_tag"]), nil
}

// extractRTPStats sums the packet counters of an RTPEngine NG query response.
// The response shape is tags -> <tag> -> medias[] -> streams[] -> stats.packets
// (the NG query response of RTPEngine; a stream carries "stats": {"packets", "bytes", "errors"}).
//
// This is valid for an outgoing call (see RTPStats). The tag equal to fromTag is the internal (Asterisk) side: its packets are what RTPEngine got from Asterisk,
// so they are OutboundPackets. The packets of every other tag are what RTPEngine got from the provider, so
// they are InboundPackets. Missing keys or unexpected types are skipped without failing.
//
// RTCP streams are not summed. NOTE: how RTPEngine marks an RTCP stream in the query response was not verified
// against a live RTPEngine. It is assumed to be either the string "RTCP" in the stream's "flags" array or a true
// "rtcp" key.
func extractRTPStats(queryRes map[string]interface{}, fromTag string) *rtpstat.Stats {
	res := &rtpstat.Stats{}

	// Without the from tag the sides can not be told apart: report no statistics rather than a wrong direction.
	if fromTag == "" {
		return res
	}

	tags, ok := queryRes["tags"].(map[string]interface{})
	if !ok {
		return res
	}

	for tagKey, tagRaw := range tags {
		tag, ok := tagRaw.(map[string]interface{})
		if !ok {
			continue
		}
		medias, ok := tag["medias"].([]interface{})
		if !ok {
			continue
		}

		internal := tagKey == fromTag
		for _, mediaRaw := range medias {
			media, ok := mediaRaw.(map[string]interface{})
			if !ok {
				continue
			}
			streams, ok := media["streams"].([]interface{})
			if !ok {
				continue
			}

			for _, streamRaw := range streams {
				stream, ok := streamRaw.(map[string]interface{})
				if !ok || isRTCPStream(stream) {
					continue
				}

				packets, ok := streamPackets(stream)
				if !ok {
					continue
				}
				res.Available = true

				if internal {
					res.OutboundPackets += packets
					continue
				}
				res.InboundPackets += packets
				if codec, okCodec := stream["codec"].(string); okCodec && res.Codec == "" {
					res.Codec = codec
				}
			}
		}
	}

	return res
}

// isRTCPStream reports whether the stream is marked as RTCP. See the note of extractRTPStats: unverified.
func isRTCPStream(stream map[string]interface{}) bool {
	if v, ok := stream["rtcp"].(bool); ok && v {
		return true
	}
	flags, ok := stream["flags"].([]interface{})
	if !ok {
		return false
	}
	for _, f := range flags {
		if s, ok := f.(string); ok && s == "RTCP" {
			return true
		}
	}
	return false
}

// streamPackets returns stats.packets of the stream. ok is false when it is missing or not a number.
func streamPackets(stream map[string]interface{}) (int64, bool) {
	stats, ok := stream["stats"].(map[string]interface{})
	if !ok {
		return 0, false
	}

	switch p := stats["packets"].(type) {
	case float64:
		return int64(p), true
	case int:
		return int64(p), true
	case int64:
		return p, true
	default:
		return 0, false
	}
}
