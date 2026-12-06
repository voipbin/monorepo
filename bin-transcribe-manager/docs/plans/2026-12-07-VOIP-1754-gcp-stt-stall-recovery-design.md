# GCP STT stream stall recovery (VOIP-1754)

## Problem

A GCP streaming recognition stream can stop producing text finals while the call audio keeps flowing: a
speech ends with an interim result and a final result without text, or with no event at all. The same
call recognized by AWS at the same time is fine, and a new GCP stream on the same call is fine most of
the time. `gcpRun` returned `nil` whenever a stream ended, so nothing recovered it, and the end of the
Recv loop was logged at debug level only.

## Findings that shape the design

- `UseEnhanced: true` without `Model` is kept. The `RecognitionConfig.use_enhanced` contract is that an
  enhanced model is chosen when one exists for the audio and the standard model is used otherwise. The
  setting is a no-op when no enhanced model exists, a model name would have to be chosen per language
  (`phone_call` supports a limited set of languages), and there is no measurement that a change is better.
- The audio is sent as 20 ms frames in real time on one stream; the Recv loop ends on any error. No defect
  was found in the send and receive code. A final result with empty text is sent by the service, not
  made up by the client, so that kind of stall is service behavior. A stream that gives no event at all
  can not be told apart from outside.
- The only reader of the Asterisk websocket was the media loop of the running provider. A replacement of the
  provider stream needs the reader to survive it.

## Design

1. One media reader per streaming (`sttSession.readMedia`). It reads the websocket for the whole life of
   the streaming and hands the frames to the running provider stream over a bounded channel. A full
   channel drops the frame (one info line per burst); the reader never blocks, so the control frames of the
   websocket are always answered. The provider media loops read from the channel and never from the
   websocket, so there is no second reader and no read deadline.
2. One result processor per streaming. It holds the speaking state and the start time of the offsets, so
   a replacement keeps the offsets increasing, and a speech that was open when the stream was replaced
   is closed with `speech_ended` (`closeSpeech`) so the events stay in pairs.
3. `stallDetector`. A stall is: an evidence of speech (an interim result, a final without text, or voiced
   input audio of at least 2 s with RMS of 400 or more) that is not resolved by a final with text for 8 s,
   while no interim result arrived in the last 4 s. Silence alone never stalls a stream, and a long speech
   whose interim results keep coming does not. Recoveries are at least 15 s apart, and the interval doubles
   (up to 8 minutes) for every further recovery in a row that rested on voiced audio alone and that no text
   final followed, so a sound that never becomes text (a tone, music) can not make the streaming switch
   providers without end. Recoveries on an interim result or a final without text come from the service
   and keep the base interval. A text final restores the base interval.
4. `superviseSTT` runs the provider streams. At the start the providers are tried in the existing order.
   On a stall it cancels the stream, waits until the stream and all of its goroutines have ended, closes
   the open speech, and starts the next provider in the order (wrapping around). When that provider can
   not be started (no credential, the language is not supported), the stalled provider is started again.
   When nothing can be started, the candidates are tried again after a pause that doubles (1 s, 2 s, 4 s,
   8 s), for 5 rounds;
   then one warning is logged and the streaming is kept without a stream. The streaming record, the
   external media and the websocket are not touched and no `streaming_stopped` event is published.
5. A stream that ends by itself (the service ended it, for example the limit of about 5 minutes of one GCP
   stream) is not recovered. Only its end is logged: warning when the media is still running, debug or
   info for a call end, a stop, or a stream that was replaced.

## Thresholds

The values are estimates, not measurements of this service; they are constants of `defaultStallConfig`.

- 8 s without a text final: a healthy stream answers a speech with a text final within about 1 to 2 s of
  the end of the speech, and the recorded turns of the reproduction are 3 to 7 s long, so 8 s from the
  first evidence is after a normal turn. It is shorter than the 15 s turn spacing of the reproduction, so
  a stall found at one turn is replaced before the next turn.
- 4 s without an interim result: a speech that goes on keeps producing interim results; the 4 s covers the
  pause before a final.
- RMS 400 (about -38 dBFS) for 2 s: telephone line noise is far lower and a speech turn is longer than 2 s.
  A tone burst of 1 s does not count. A steady tone or music above the level does count as an evidence;
  the doubling interval bounds what that costs: after the first replacement on voiced audio alone the
  next one is possible 15 s later, after the second 30 s later, then 60 s, up to 8 minutes, and every
  replacement logs a warning. A pending voiced-audio evidence that an interim result or a final without text
  follows is classified by the service evidence and does not double the interval.
- 15 s base interval: short enough that a replacement stream that stalls again (about every second new
  stream in the reproduction) is usually replaced before the next turn at the 15 s spacing of the early turns of
  the reproduction, long enough that the churn is bounded.

## Limits

- A stream that ends by itself right after a replacement leaves the streaming without a stream; the end of
  a stream is logged (a warning from the result side, and one info line from the supervisor that says the
  streaming is kept without a stream), and nothing is recovered, as before.
- While a stream is being replaced (up to about 15 s when no stream can be started) the buffer keeps the
  oldest 1 s of audio and drops the newer frames, so the new stream first gets that 1 s and then the
  current audio. The loss is the audio of the gap, which is small next to the stalled stream it replaces.
- The audio format constant of the energy measure (`mediaBytesPerSecond`) follows the 8 kHz 16 bit format
  that both providers are given; a different format needs the constant changed with it.
- A speech that is not recognized because the language is not the configured one, hold music or a very
  noisy line can look like a speech to the audio level. Such a replacement shows `evidence: voiced_audio` in
  the warning, which is what a false positive count should look at.
- A final without text counts as an evidence of speech, so a healthy stream that hears a cough and then 8 s
  of nothing is replaced once; this follows the definition of a stall (a final without text is an evidence
  of speech) and is the cost of recovering the stalls that start with an empty final, which were most of the
  observed ones. The warning of every replacement carries the kind of the evidence
  (`interim`, `empty_final`, `voiced_audio`) so the replacements can be classified.
- Several stalls in a row can still lose turns: a stream that stalls again right after a replacement is
  replaced again no sooner than 15 s later (and later when the evidence is voiced audio alone). With a
  re-stall rate of about 46% per new stream in the reproduction, two re-stalls in a row follow about one
  stall in five, and they can lose three turns at the 15 s spacing. This is an estimate from the
  reproduction numbers, not a measurement.
- The old stream is cancelled before the new one is known to start. When no stream can be started in the 5
  rounds (about 15 s) the streaming is left without a stream, where the stalled stream might have woken
  up by itself. This is the price of the replacement and is logged once as a warning; the start failures
  are logged as errors (up to three lines per candidate per round: the error of the stream start, of the run and of the handling).
- A repeating tone with short pauses (a pause below 1.5 s), a train of DTMF tones or noise with short gaps
  counts as voiced audio like a steady tone; the doubling interval bounds it.
- When the stalled provider is the only one, the new stream is the same provider; the recovery then
  depends on the new stream being healthy.

## Logs

Warning: stall detected (evidence kind, ages), replacement, give-up, the unexpected end of a result stream,
the service closing the audio stream. Error: a candidate that can not be started (at most 5 rounds).
No secret and no speech text is logged by the new messages. Info or lower: the media end, dropped media
frames.

## Not changed

No new setting, no global flag, no change of the provider order, no change of the events and the API.
No database change. The thresholds are constants of `defaultStallConfig`.

## Verification

Unit tests: the detector (silence, long speech with interim results, text final, empty final, voiced audio,
minimum interval), the supervisor with scripted providers (switch to the next provider, no next provider,
next provider fails to start, give up after 5 rounds with one warning, no switch without a stall, no switch
at a normal end, bounded start count and log when every stream stalls, event pairs and offsets), the media
ending (no stall action and no stall warning once the media has ended, no replacement of a stream after a
normal end), the doubling on voiced audio only, the closing of an open speech before the next stream starts,
the wait for the goroutines of a cancelled stream, the GCP Recv end log levels, and a run against a fake GCP
service that never answers.
