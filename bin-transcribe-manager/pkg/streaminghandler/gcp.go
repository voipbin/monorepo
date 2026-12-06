package streaminghandler

import (
	"context"
	"fmt"
	"io"

	"cloud.google.com/go/speech/apiv1/speechpb"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/status"

	"monorepo/bin-transcribe-manager/models/streaming"
)

// gcpRun runs one stt stream using the gcp. It returns an error only when the stream could not be
// started; otherwise it returns after the stream and its goroutines have finished, which is when
// ctx is cancelled, the service ended the stream or the media ended.
func (h *streamingHandler) gcpRun(ctx context.Context, sess *sttSession) error {
	if h.gcpClient == nil {
		return fmt.Errorf("GCP provider not initialized")
	}

	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "gcpRun",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	streamClient, err := h.gcpInit(ctx, st)
	if err != nil {
		log.Errorf("Could not create streaming client: %v", err)
		return err
	}

	h.gcpRunStream(ctx, cancel, sess, streamClient)
	log.Debugf("Finished the gcp process. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)

	return nil
}

// gcpRunStream runs the result and media goroutines of a started stream until both have finished.
func (h *streamingHandler) gcpRunStream(ctx context.Context, cancel context.CancelFunc, sess *sttSession, streamClient speechpb.Speech_StreamingRecognizeClient) {
	runStreamLoops(ctx,
		func() { h.gcpProcessResult(ctx, cancel, sess, streamClient) },
		func() { h.gcpProcessMedia(ctx, cancel, sess, streamClient) },
	)
}

// gcpInit inits the gcp process
func (h *streamingHandler) gcpInit(ctx context.Context, st *streaming.Streaming) (speechpb.Speech_StreamingRecognizeClient, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "gcpInit",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})

	// create stt client
	res, err := h.gcpClient.StreamingRecognize(ctx)
	if err != nil {
		log.Errorf("Could not create a client for speech. err: %v", err)
		return nil, err
	}

	streamingConfig := speechpb.StreamingRecognitionConfig{
		Config: &speechpb.RecognitionConfig{
			Encoding:                   defaultGCPEncoding,
			SampleRateHertz:            int32(defaultGCPSampleRate),
			AudioChannelCount:          int32(defaultGCPAudioChannelCount),
			LanguageCode:               st.Language,
			EnableAutomaticPunctuation: true,
			UseEnhanced:                true,
			// Model:                      "phone_call", // note: we can not use the phone_call model because it supports only limited languages
		},
		InterimResults: true,
	}

	// init config
	if err := res.Send(&speechpb.StreamingRecognizeRequest{
		StreamingRequest: &speechpb.StreamingRecognizeRequest_StreamingConfig{
			StreamingConfig: &streamingConfig,
		},
	}); err != nil {
		log.Errorf("Could not send the stream recognition request. err: %v", err)
		return nil, err
	}

	return res, nil
}

// gcpProcessResult handles transcript result from the google stt
func (h *streamingHandler) gcpProcessResult(ctx context.Context, cancel context.CancelFunc, sess *sttSession, streamClient speechpb.Speech_StreamingRecognizeClient) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "gcpProcessResult",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	log.Debugf("Starting gcpProcessResult. transcribe_id: %s", st.TranscribeID)

	defer func() {
		log.Debugf("Finished gcpProcessResult. transcribe_id: %s", st.TranscribeID)
		cancel()
	}()

	rp := sess.rp
	for {
		if ctx.Err() != nil {
			log.Debugf("Context has finished. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)
			return
		}

		resp, err := streamClient.Recv()
		if err != nil {
			if ctx.Err() != nil || sess.isMediaClosed() {
				// the stream was closed on our side: the call ended, stop, or the stream was replaced
				log.Debugf("The result stream has finished. err: %v", err)
				return
			}

			// the service ended the stream or the connection failed while the media is still running
			log.Warnf("The GCP result stream ended unexpectedly. code: %s, err: %v", status.Code(err), err)
			return
		}

		for _, result := range resp.Results {
			message := ""
			if len(result.Alternatives) > 0 {
				message = result.Alternatives[0].Transcript
			}
			rp.process(ctx, sttResult{isFinal: result.IsFinal, message: message})
		}
	}
}

// gcpProcessMedia sends the media frames of the session to the google stt
func (h *streamingHandler) gcpProcessMedia(ctx context.Context, cancel context.CancelFunc, sess *sttSession, streamClient speechpb.Speech_StreamingRecognizeClient) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "gcpProcessMedia",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	log.Debugf("Starting gcpProcessMedia. transcribe_id: %s", st.TranscribeID)
	defer func() {
		log.Debugf("Finished gcpProcessMedia. transcribe_id: %s", st.TranscribeID)
		cancel()
	}()

	for {
		if ctx.Err() != nil {
			log.Debugf("Context has finished. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)
			return
		}

		var data []byte
		var ok bool
		select {
		case <-ctx.Done():
			log.Debugf("Context has finished. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)
			return

		case data, ok = <-sess.frames:
			if !ok {
				log.Infof("The media has ended. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)
				return
			}
		}

		if errSend := streamClient.Send(&speechpb.StreamingRecognizeRequest{
			StreamingRequest: &speechpb.StreamingRecognizeRequest_AudioContent{
				AudioContent: data,
			},
		}); errSend != nil {
			if ctx.Err() == nil {
				// logged here: the end of this loop cancels the stream, so the result side can no
				// longer tell that the service ended it
				if errSend == io.EOF {
					log.Warn("The GCP service has closed the stream. Stopping the audio.")
				} else {
					log.Errorf("Could not send audio data correctly. err: %v", errSend)
				}
			}
			return
		}
	}
}
