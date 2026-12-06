package streaminghandler

import (
	"context"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/transcribestreaming"
	"github.com/aws/aws-sdk-go-v2/service/transcribestreaming/types"
	"github.com/sirupsen/logrus"

	"monorepo/bin-transcribe-manager/models/streaming"
)

// awsEventStream abstracts the AWS Transcribe event stream for testing.
type awsEventStream interface {
	Events() <-chan types.TranscriptResultStream
	Close() error
}

func awsNewClient(accessKey string, secretKey string) (*transcribestreaming.Client, error) {
	cfg, err := config.LoadDefaultConfig(
		context.Background(),
		config.WithRegion(defaultAWSRegion),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS SDK v2 config: %w", err)
	}

	res := transcribestreaming.NewFromConfig(cfg)
	return res, nil
}

// awsRun runs one STT stream using AWS Transcribe Streaming. It returns an error only when the
// stream could not be started; otherwise it returns after the stream and its goroutines have
// finished.
func (h *streamingHandler) awsRun(ctx context.Context, sess *sttSession, awsClient *transcribestreaming.Client) error {
	if awsClient == nil {
		return fmt.Errorf("AWS provider not initialized")
	}

	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "awsRun",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	streamClient, err := h.awsInit(ctx, st, awsClient)
	if err != nil {
		log.Errorf("Could not create streaming client: %v", err)
		return err
	}

	runStreamLoops(ctx,
		func() { h.awsProcessResult(ctx, cancel, sess, streamClient) },
		func() { h.awsProcessMedia(ctx, cancel, sess, streamClient) },
	)
	log.Debugf("Finished the AWS process. transcribe_id: %s, streaming_id: %s", st.TranscribeID, st.ID)

	return nil
}

// awsInit initializes the AWS Transcribe Streaming client
func (h *streamingHandler) awsInit(ctx context.Context, st *streaming.Streaming, awsClient *transcribestreaming.Client) (*transcribestreaming.StartStreamTranscriptionOutput, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "awsInit",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})

	input := &transcribestreaming.StartStreamTranscriptionInput{
		LanguageCode:         types.LanguageCode(st.Language),
		MediaEncoding:        types.MediaEncoding(defaultAWSEncoding),
		MediaSampleRateHertz: aws.Int32(defaultAWSSampleRate),
	}

	res, err := awsClient.StartStreamTranscription(ctx, input)
	if err != nil {
		log.Errorf("Could not create a client for speech. err: %v", err)
		return nil, err
	}

	return res, nil
}

// awsProcessResult handles transcript results from AWS Transcribe
func (h *streamingHandler) awsProcessResult(ctx context.Context, cancel context.CancelFunc, sess *sttSession, streamClient *transcribestreaming.StartStreamTranscriptionOutput) {
	stream := streamClient.GetStream()
	h.awsProcessEvents(ctx, cancel, sess, stream)
}

// awsProcessEvents processes events from an AWS event stream.
func (h *streamingHandler) awsProcessEvents(ctx context.Context, cancel context.CancelFunc, sess *sttSession, stream awsEventStream) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "awsProcessEvents",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	log.Debugf("Starting awsProcessEvents. transcribe_id: %s", st.TranscribeID)

	defer func() {
		log.Debugf("Finished awsProcessEvents. transcribe_id: %s", st.TranscribeID)
		_ = stream.Close()
		cancel()
	}()

	rp := sess.rp
	for {
		select {
		case <-ctx.Done():
			log.Debug("Context canceled, stopping awsProcessEvents.")
			return

		case event, ok := <-stream.Events():
			if !ok {
				if ctx.Err() != nil || sess.isMediaClosed() {
					log.Debug("TranscriptResultStream closed.")
				} else {
					log.Warn("The AWS result stream ended unexpectedly.")
				}
				return
			}

			transcriptEvent, ok := event.(*types.TranscriptResultStreamMemberTranscriptEvent)
			if !ok {
				continue
			}

			for _, result := range transcriptEvent.Value.Transcript.Results {
				message := ""
				if len(result.Alternatives) > 0 && result.Alternatives[0].Transcript != nil {
					message = *result.Alternatives[0].Transcript
				}
				rp.process(ctx, sttResult{isFinal: !result.IsPartial, message: message})
			}
		}
	}
}

// awsProcessMedia sends the media frames of the session to AWS Transcribe
func (h *streamingHandler) awsProcessMedia(ctx context.Context, cancel context.CancelFunc, sess *sttSession, streamClient *transcribestreaming.StartStreamTranscriptionOutput) {
	st := sess.st
	log := logrus.WithFields(logrus.Fields{
		"func":          "awsProcessMedia",
		"streaming_id":  st.ID,
		"transcribe_id": st.TranscribeID,
	})
	log.Debugf("Starting awsProcessMedia. transcribe_id: %s", st.TranscribeID)
	defer func() {
		log.Debugf("Finished awsProcessMedia. transcribe_id: %s", st.TranscribeID)
		cancel()
	}()

	stream := streamClient.GetStream()
	defer func() {
		_ = stream.Close()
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

		if errSend := stream.Send(ctx, &types.AudioStreamMemberAudioEvent{
			Value: types.AudioEvent{
				AudioChunk: data,
			},
		}); errSend != nil {
			if ctx.Err() == nil {
				// logged here: the end of this loop cancels the stream, so the result side can no
				// longer tell that the service ended it
				if errSend == io.EOF {
					log.Warn("The AWS service has closed the stream. Stopping the audio.")
				} else {
					log.Errorf("Could not send audio data correctly. err: %v", errSend)
				}
			}
			return
		}
	}
}
