package streaminghandler

import (
	"math"
	"sync"
	"time"
)

// stallConfig holds the thresholds of the stall detection. The values are fixed by
// defaultStallConfig; tests build shorter ones.
type stallConfig struct {
	// timeout is how long a speech evidence may stay without a text final before the stream is
	// regarded as stalled.
	timeout time.Duration

	// interimQuiet is how long no interim result must have arrived. While interim results keep
	// coming the speaker is still talking and the stream is alive.
	interimQuiet time.Duration

	// minSwitchInterval is the shortest time between two stall recoveries of one streaming. It
	// doubles for every further recovery in a row that rested on voiced audio alone and
	// that no text final followed (up to maxFutileShift doublings), which bounds the churn that a sound which never becomes text (a tone, music)
	// could cause. A text final restores the base interval.
	minSwitchInterval time.Duration

	// voicedMin is how much voiced audio must be seen, without any result, to count as a speech
	// evidence of its own. voicedGap is the silence that forgets the voiced audio seen so far.
	voicedMin time.Duration
	voicedGap time.Duration

	// rmsThreshold is the RMS level (16 bit samples) from which a frame is voiced.
	rmsThreshold float64

	// checkInterval is how often the supervisor looks at the detector.
	checkInterval time.Duration

	// resumeBackoff is the pause before the first new round of starting a replacement stream. It
	// doubles for every further round.
	resumeBackoff time.Duration
}

// kinds of the evidence of a speech
const (
	evidenceInterim     = "interim"
	evidenceEmptyFinal  = "empty_final"
	evidenceVoicedAudio = "voiced_audio"
)

// maxFutileShift caps the doubling of minSwitchInterval (base 15 s: at most 8 minutes).
const maxFutileShift = 5

// audio format of the media frames: 8 kHz, 16 bit, mono signed linear PCM (defaultFormat).
const (
	mediaBytesPerSecond = defaultGCPSampleRate * 2
)

func defaultStallConfig() stallConfig {
	return stallConfig{
		timeout:           8 * time.Second,
		interimQuiet:      4 * time.Second,
		minSwitchInterval: 15 * time.Second,
		voicedMin:         2 * time.Second,
		voicedGap:         1500 * time.Millisecond,
		rmsThreshold:      400,
		checkInterval:     time.Second,
		resumeBackoff:     time.Second,
	}
}

// stallDetector decides whether the stream of one streaming is stalled: there is an evidence of
// speech (an interim result, a final result without text, or voiced input audio) but no final
// result with text arrived within the timeout, and no interim result is still arriving.
// Silence alone never stalls a stream.
//
// All methods take the current time so the decisions are testable. It is safe for concurrent use:
// the media reader feeds the audio, the result processor feeds the results, and the supervisor
// asks.
type stallDetector struct {
	cfg stallConfig

	mu sync.Mutex

	pending      bool      // an evidence exists and no text final has come since
	pendingSince time.Time // when the first unresolved evidence was seen
	pendingKind  string    // what the first unresolved evidence was
	lastInterim  time.Time // the last interim result
	lastSwitch   time.Time // the start of the stream that replaced a stalled one
	lastProgress time.Time // the last sign that the service is processing the audio (see observeProgress)
	futile       int       // recoveries on voiced audio alone in a row that no text final followed

	voiced  time.Duration // voiced audio seen without a result in between
	silence time.Duration // consecutive unvoiced audio
}

func newStallDetector(cfg stallConfig) *stallDetector {
	return &stallDetector{cfg: cfg}
}

// markPending records an unresolved speech evidence. The caller holds the lock.
func (d *stallDetector) markPending(now time.Time, kind string) {
	if d.pending {
		return
	}
	d.pending = true
	d.pendingSince = now
	d.pendingKind = kind
}

// upgradeKind makes an evidence from the service replace a pending evidence that rests on the
// audio level alone, so the stall is classified by the better evidence. The caller holds the lock.
func (d *stallDetector) upgradeKind(kind string) {
	if d.pending && d.pendingKind == evidenceVoicedAudio {
		d.pendingKind = kind
	}
}

// observeInterim records an interim result.
func (d *stallDetector) observeInterim(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.lastInterim = now
	d.voiced, d.silence = 0, 0
	d.markPending(now, evidenceInterim)
	d.upgradeKind(evidenceInterim)
}

// observeFinal records a final result. A final with text resolves every evidence; a final without
// text is itself an evidence of speech that did not become text.
func (d *stallDetector) observeFinal(now time.Time, hasText bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.voiced, d.silence = 0, 0
	if hasText {
		d.pending = false
		d.futile = 0
		return
	}
	d.markPending(now, evidenceEmptyFinal)
	d.upgradeKind(evidenceEmptyFinal)
}

// observeProgress records that the service is processing the audio. A service that answers a
// sound that is not a speech with nothing (the local STT) sends it so that the audio level alone
// does not stall the stream: while the progress keeps coming within the timeout, a voiced audio
// evidence is not a stall. The evidence of the service itself (interim, final without text) is not
// affected, and neither are the providers that never report a progress.
func (d *stallDetector) observeProgress(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.lastProgress = now
}

// observeAudio records one media frame (16 bit little endian samples). Voiced audio that no
// result explains for voicedMin is an evidence of speech too: it is the only sign of a stream that
// does not answer at all.
func (d *stallDetector) observeAudio(now time.Time, frame []byte) {
	if len(frame) < 2 {
		return
	}

	frameLen := time.Duration(len(frame)) * time.Second / mediaBytesPerSecond
	voiced := frameRMS(frame) >= d.cfg.rmsThreshold

	d.mu.Lock()
	defer d.mu.Unlock()

	if !voiced {
		d.silence += frameLen
		if d.silence >= d.cfg.voicedGap {
			d.voiced = 0
		}
		return
	}

	d.silence = 0
	d.voiced += frameLen
	if d.voiced >= d.cfg.voicedMin {
		d.markPending(now, evidenceVoicedAudio)
	}
}

// stalled tells whether the current stream is stalled, and the kind of the first unresolved
// evidence and its age for the log.
func (d *stallDetector) stalled(now time.Time) (bool, string, time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.pending {
		return false, "", 0
	}

	age := now.Sub(d.pendingSince)
	if age < d.cfg.timeout {
		return false, "", 0
	}
	if !d.lastInterim.IsZero() && now.Sub(d.lastInterim) < d.cfg.interimQuiet {
		return false, "", 0
	}
	if d.pendingKind == evidenceVoicedAudio && !d.lastProgress.IsZero() && now.Sub(d.lastProgress) < d.cfg.timeout {
		return false, "", 0
	}
	if now.Sub(d.lastSwitch) < d.cfg.minSwitchInterval<<min(max(d.futile-1, 0), maxFutileShift) {
		return false, "", 0
	}

	return true, d.pendingKind, age
}

// reset forgets everything seen. It is called when a new provider stream starts. isSwitch is true
// when the stream replaces a stalled one: only then the minimum interval between two recoveries
// counts from now.
func (d *stallDetector) reset(now time.Time, isSwitch bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.pending = false
	d.pendingSince = time.Time{}
	d.pendingKind = ""
	d.lastInterim = time.Time{}
	d.lastProgress = time.Time{}
	if isSwitch {
		d.lastSwitch = now
	}
	d.voiced, d.silence = 0, 0
}

// noteRecovery records that a stalled stream is being replaced. Only a recovery that rests on voiced
// audio alone counts as futile: an interim result or a final without text is sent by the service,
// the audio level is the evidence that a sound which is not a speech can fake.
func (d *stallDetector) noteRecovery(kind string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if kind == evidenceVoicedAudio {
		d.futile++
	}
}

// frameRMS returns the RMS level of 16 bit little endian samples.
func frameRMS(frame []byte) float64 {
	n := len(frame) / 2
	if n == 0 {
		return 0
	}

	var sum float64
	for i := 0; i < n; i++ {
		s := float64(int16(uint16(frame[2*i]) | uint16(frame[2*i+1])<<8))
		sum += s * s
	}

	return math.Sqrt(sum / float64(n))
}
