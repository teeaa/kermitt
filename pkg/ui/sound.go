package ui

import (
	"bytes"
	"context"
	"encoding/binary"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

const chimeRate = 44100

// chimeWAV is a bell of two tones, E5 and then A5.
var chimeWAV = sync.OnceValue(func() []byte {
	samples := make([]int16, chimeRate/2)
	for _, tone := range []struct{ freq, start, duration float64 }{{659.25, 0, 0.15}, {880, 0.12, 0.35}} {
		for i := range samples {
			t := float64(i)/chimeRate - tone.start
			if t < 0 || t > tone.duration {
				continue
			}
			gain := 0.2 * t / 0.02 // a short rise, then an exponential fall
			if t > 0.02 {
				gain = 0.2 * math.Pow(0.0001/0.2, (t-0.02)/(tone.duration-0.02))
			}
			samples[i] += int16(gain * math.Sin(2*math.Pi*tone.freq*t) * math.MaxInt16)
		}
	}
	size := uint32(len(samples) * 2)
	var out bytes.Buffer
	for _, v := range []any{
		[]byte("RIFF"), 36 + size, []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1),
		uint32(chimeRate), uint32(chimeRate * 2), uint16(2), uint16(16), []byte("data"), size, samples,
	} {
		_ = binary.Write(&out, binary.LittleEndian, v) // a bytes.Buffer takes everything
	}
	return out.Bytes()
})

var chimePlaying atomic.Bool

// playChime plays the alert sound with the system's own player, without waiting for it. It does nothing while
// the sound still plays.
func playChime() {
	if !chimePlaying.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer chimePlaying.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		dir, err := os.MkdirTemp("", "kermitt-chime-")
		if err != nil {
			slog.Warn("[AUDIO] Could not play the alert sound", "error", err)
			return
		}
		defer os.RemoveAll(dir)
		file := filepath.Join(dir, "chime.wav")
		if err = os.WriteFile(file, chimeWAV(), 0o600); err == nil {
			switch runtime.GOOS {
			case "darwin":
				err = exec.CommandContext(ctx, "/usr/bin/afplay", file).Run()
			case "windows":
				cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command",
					"(New-Object Media.SoundPlayer $env:KERMITT_CHIME).PlaySync()")
				cmd.Env = append(os.Environ(), "KERMITT_CHIME="+file)
				err = cmd.Run()
			default:
				if err = exec.CommandContext(ctx, "paplay", file).Run(); err != nil {
					err = exec.CommandContext(ctx, "aplay", "-q", file).Run()
				}
			}
		}
		if err != nil {
			slog.Warn("[AUDIO] Could not play the alert sound", "error", err)
		}
	}()
}

var (
	goneChimeMu   sync.Mutex
	goneChimeLast time.Time
)

// playPodGoneChime plays the sound when a pod in an open log is gone, once for several at a time.
func playPodGoneChime(p *prefs) {
	if s := p.alerts(); !s.Enabled || !s.Sound {
		return
	}
	goneChimeMu.Lock()
	defer goneChimeMu.Unlock()
	if time.Since(goneChimeLast) < 1500*time.Millisecond {
		return
	}
	goneChimeLast = time.Now()
	playChime()
}
