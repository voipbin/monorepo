package streaminghandler

import (
	"encoding/binary"
	"testing"
	"time"
)

func testStallConfig() stallConfig {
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

// pcmFrame returns a 20 ms frame (160 samples) of a constant level.
func pcmFrame(level int16) []byte {
	res := make([]byte, 320)
	for i := 0; i < 160; i++ {
		binary.LittleEndian.PutUint16(res[2*i:], uint16(level))
	}

	return res
}

// feedAudio feeds 20 ms frames of the level from start for the duration and returns the end time.
func feedAudio(d *stallDetector, start time.Time, dur time.Duration, level int16) time.Time {
	now := start
	for elapsed := time.Duration(0); elapsed < dur; elapsed += 20 * time.Millisecond {
		now = now.Add(20 * time.Millisecond)
		d.observeAudio(now, pcmFrame(level))
	}

	return now
}

func Test_stallDetector_stalled(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name string

		// events plays the inputs on the detector and returns the time to ask at
		events func(d *stallDetector) time.Time

		expectStalled bool
		expectKind    string
	}{
		{
			name: "nothing seen is not a stall",
			events: func(d *stallDetector) time.Time {
				return t0.Add(time.Hour)
			},
		},
		{
			name: "silence alone is not a stall",
			events: func(d *stallDetector) time.Time {
				end := feedAudio(d, t0, 60*time.Second, 0)
				return end
			},
		},
		{
			name: "low level noise is not a stall",
			events: func(d *stallDetector) time.Time {
				end := feedAudio(d, t0, 60*time.Second, 100)
				return end
			},
		},
		{
			name: "interim without final is a stall after the timeout",
			events: func(d *stallDetector) time.Time {
				d.observeInterim(t0)
				return t0.Add(9 * time.Second)
			},
			expectStalled: true,
			expectKind:    "interim",
		},
		{
			name: "interim without final is not a stall before the timeout",
			events: func(d *stallDetector) time.Time {
				d.observeInterim(t0)
				return t0.Add(7 * time.Second)
			},
		},
		{
			name: "interim results that keep coming are a long speech",
			events: func(d *stallDetector) time.Time {
				for i := 0; i < 60; i++ {
					d.observeInterim(t0.Add(time.Duration(i) * time.Second))
				}
				return t0.Add(60 * time.Second)
			},
		},
		{
			name: "the long speech is a stall when the interim results stop",
			events: func(d *stallDetector) time.Time {
				for i := 0; i < 20; i++ {
					d.observeInterim(t0.Add(time.Duration(i) * time.Second))
				}
				return t0.Add(19*time.Second + 5*time.Second)
			},
			expectStalled: true,
			expectKind:    "interim",
		},
		{
			name: "final with text resolves the evidence",
			events: func(d *stallDetector) time.Time {
				d.observeInterim(t0)
				d.observeFinal(t0.Add(2*time.Second), true)
				return t0.Add(time.Hour)
			},
		},
		{
			name: "final without text is a speech evidence",
			events: func(d *stallDetector) time.Time {
				d.observeInterim(t0)
				d.observeFinal(t0.Add(time.Second), false)
				return t0.Add(10 * time.Second)
			},
			expectStalled: true,
			expectKind:    "interim",
		},
		{
			name: "final without text alone",
			events: func(d *stallDetector) time.Time {
				d.observeFinal(t0, false)
				return t0.Add(9 * time.Second)
			},
			expectStalled: true,
			expectKind:    "empty_final",
		},
		{
			name: "a text final after an empty final resolves it",
			events: func(d *stallDetector) time.Time {
				d.observeFinal(t0, false)
				d.observeFinal(t0.Add(3*time.Second), true)
				return t0.Add(time.Hour)
			},
		},
		{
			name: "voiced audio without any result is a stall",
			events: func(d *stallDetector) time.Time {
				end := feedAudio(d, t0, 4*time.Second, 3000)
				return end.Add(9 * time.Second)
			},
			expectStalled: true,
			expectKind:    "voiced_audio",
		},
		{
			name: "short tone bursts are not a speech",
			events: func(d *stallDetector) time.Time {
				now := t0
				for i := 0; i < 12; i++ {
					now = feedAudio(d, now, time.Second, 3000)
					now = feedAudio(d, now, 4*time.Second, 0)
				}
				return now
			},
		},
		{
			name: "voiced audio below the minimum is forgotten",
			events: func(d *stallDetector) time.Time {
				// 0.6 s of voice, a pause longer than the gap, 0.6 s of voice: never voicedMin together
				end := feedAudio(d, t0, 600*time.Millisecond, 3000)
				end = feedAudio(d, end, 2*time.Second, 0)
				end = feedAudio(d, end, 600*time.Millisecond, 3000)
				return end.Add(time.Minute)
			},
		},
		{
			name: "voiced audio explained by a text final is not a stall",
			events: func(d *stallDetector) time.Time {
				end := feedAudio(d, t0, 3*time.Second, 3000)
				d.observeInterim(end)
				d.observeFinal(end.Add(time.Second), true)
				return end.Add(time.Hour)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newStallDetector(testStallConfig())

			at := tt.events(d)
			stalled, kind, _ := d.stalled(at)
			if stalled != tt.expectStalled {
				t.Fatalf("Wrong match. expect stalled: %v, got: %v (kind: %s)", tt.expectStalled, stalled, kind)
			}
			if stalled && kind != tt.expectKind {
				t.Errorf("Wrong match. expect kind: %s, got: %s", tt.expectKind, kind)
			}
		})
	}
}

func Test_stallDetector_minSwitchInterval(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	d := newStallDetector(testStallConfig())

	// the first stream of a streaming may be replaced at once
	d.reset(t0, false)
	d.observeFinal(t0, false)
	if stalled, _, _ := d.stalled(t0.Add(9 * time.Second)); !stalled {
		t.Fatalf("Wrong match. expect: the first stream stalled")
	}

	// a stream that replaced a stalled one is not replaced again within the interval
	d.noteRecovery(evidenceVoicedAudio)
	d.reset(t0.Add(10*time.Second), true)
	d.observeFinal(t0.Add(10*time.Second), false)
	if stalled, _, _ := d.stalled(t0.Add(24 * time.Second)); stalled {
		t.Errorf("Wrong match. expect: no second recovery within the minimum interval")
	}
	if stalled, _, _ := d.stalled(t0.Add(26 * time.Second)); !stalled {
		t.Errorf("Wrong match. expect: a recovery after the minimum interval")
	}

	// the interval doubles for the next recovery in a row that no text final followed
	d.noteRecovery(evidenceVoicedAudio)
	d.reset(t0.Add(30*time.Second), true)
	d.observeFinal(t0.Add(30*time.Second), false)
	if stalled, _, _ := d.stalled(t0.Add(59 * time.Second)); stalled {
		t.Errorf("Wrong match. expect: the interval doubled after a recovery without a text final")
	}
	if stalled, _, _ := d.stalled(t0.Add(61 * time.Second)); !stalled {
		t.Errorf("Wrong match. expect: a recovery after the doubled interval")
	}

	// a recovery on an evidence from the service does not double the interval
	d.noteRecovery(evidenceInterim)
	if d.futile != 2 {
		t.Errorf("Wrong match. expect: 2 futile recoveries, got: %d", d.futile)
	}

	// a text final restores the base interval
	d.observeFinal(t0.Add(62*time.Second), true)
	d.noteRecovery(evidenceVoicedAudio)
	d.reset(t0.Add(70*time.Second), true)
	d.observeFinal(t0.Add(70*time.Second), false)
	if stalled, _, _ := d.stalled(t0.Add(86 * time.Second)); !stalled {
		t.Errorf("Wrong match. expect: the base interval after a text final")
	}
}

func Test_stallDetector_intervalIsCapped(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	d := newStallDetector(testStallConfig())

	for i := 0; i < 50; i++ {
		d.noteRecovery(evidenceVoicedAudio)
	}
	d.reset(t0, true)
	d.observeFinal(t0, false)

	// 15 s << 5 = 8 minutes
	if stalled, _, _ := d.stalled(t0.Add(8*time.Minute - time.Second)); stalled {
		t.Errorf("Wrong match. expect: no recovery before the capped interval")
	}
	if stalled, _, _ := d.stalled(t0.Add(8*time.Minute + time.Second)); !stalled {
		t.Errorf("Wrong match. expect: a recovery after the capped interval")
	}
}

func Test_stallDetector_resetForgets(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	d := newStallDetector(testStallConfig())

	d.observeInterim(t0)
	d.reset(t0.Add(time.Second), true)

	if stalled, _, _ := d.stalled(t0.Add(time.Hour)); stalled {
		t.Errorf("Wrong match. expect: nothing pending after the reset")
	}
}

func Test_frameRMS(t *testing.T) {
	tests := []struct {
		name string

		frame  []byte
		expect float64
	}{
		{"empty", nil, 0},
		{"one byte", []byte{1}, 0},
		{"constant", pcmFrame(1000), 1000},
		{"negative constant", pcmFrame(-1000), 1000},
		{"silence", pcmFrame(0), 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := frameRMS(tt.frame); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_stallDetector_serviceEvidenceReplacesVoicedKind(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	d := newStallDetector(testStallConfig())

	end := feedAudio(d, t0, 3*time.Second, 3000)
	d.observeFinal(end.Add(time.Second), false)

	stalled, kind, _ := d.stalled(end.Add(10 * time.Second))
	if !stalled || kind != evidenceEmptyFinal {
		t.Errorf("Wrong match. expect: a stall classified as empty_final, got: %v %s", stalled, kind)
	}

	// such a recovery rests on an evidence of the service: it is not counted as futile
	d.noteRecovery(kind)
	if d.futile != 0 {
		t.Errorf("Wrong match. expect: 0 futile recoveries, got: %d", d.futile)
	}
}

func Test_stallDetector_progress(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name string

		events func(d *stallDetector) time.Time

		expectStalled bool
		expectKind    string
	}{
		{
			name: "voiced audio and no progress ever is stalled (the providers that report no progress)",
			events: func(d *stallDetector) time.Time {
				end := feedAudio(d, t0, 12*time.Second, 8000)
				return end
			},
			expectStalled: true,
			expectKind:    evidenceVoicedAudio,
		},
		{
			name: "voiced audio with a recent progress is not stalled",
			events: func(d *stallDetector) time.Time {
				now := t0
				for i := 0; i < 12; i++ {
					now = feedAudio(d, now, time.Second, 8000)
					d.observeProgress(now)
				}
				return now
			},
		},
		{
			name: "voiced audio and a progress that stopped for the timeout is stalled",
			events: func(d *stallDetector) time.Time {
				now := t0
				for i := 0; i < 4; i++ {
					now = feedAudio(d, now, time.Second, 8000)
					d.observeProgress(now)
				}
				now = feedAudio(d, now, 9*time.Second, 8000)
				return now
			},
			expectStalled: true,
			expectKind:    evidenceVoicedAudio,
		},
		{
			name: "an interim without a final is stalled although the progress goes on",
			events: func(d *stallDetector) time.Time {
				now := feedAudio(d, t0, 3*time.Second, 8000)
				d.observeInterim(now)
				for i := 0; i < 14; i++ {
					now = now.Add(time.Second)
					d.observeProgress(now)
				}
				return now
			},
			expectStalled: true,
			expectKind:    evidenceInterim,
		},
		{
			name: "an interim that upgrades a voiced audio evidence lifts the suppression",
			events: func(d *stallDetector) time.Time {
				now := feedAudio(d, t0, 3*time.Second, 8000)
				d.observeProgress(now)
				d.observeInterim(now)
				for i := 0; i < 14; i++ {
					now = now.Add(time.Second)
					d.observeProgress(now)
				}
				return now
			},
			expectStalled: true,
			expectKind:    evidenceInterim,
		},
		{
			name: "a final without text is stalled although the progress goes on",
			events: func(d *stallDetector) time.Time {
				now := t0
				d.observeFinal(now, false)
				for i := 0; i < 10; i++ {
					now = now.Add(time.Second)
					d.observeProgress(now)
				}
				return now
			},
			expectStalled: true,
			expectKind:    evidenceEmptyFinal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newStallDetector(testStallConfig())
			now := tt.events(d)

			stalled, kind, _ := d.stalled(now)
			if stalled != tt.expectStalled {
				t.Fatalf("Wrong match. expect stalled: %v, got: %v", tt.expectStalled, stalled)
			}
			if kind != tt.expectKind {
				t.Errorf("Wrong match. expect kind: %q, got: %q", tt.expectKind, kind)
			}
		})
	}
}

// reset forgets the progress of the old stream. A progress that survived would never change a
// decision (the evidence of the new stream is always older than the timeout when the old progress
// is), so the field itself is checked.
func Test_stallDetector_resetForgetsProgress(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	d := newStallDetector(testStallConfig())
	d.observeProgress(t0)
	if d.lastProgress.IsZero() {
		t.Fatalf("Wrong match. expect: the progress is recorded")
	}

	d.reset(t0.Add(time.Second), true)
	if !d.lastProgress.IsZero() {
		t.Errorf("Wrong match. expect: no progress after the reset, got: %v", d.lastProgress)
	}
}
