/**
 * Notification sound generator using Web Audio API.
 * Plays a subtle, pleasant chime without needing external audio assets.
 */

let audioCtx: AudioContext | null = null;

let lastLogBeepTime = 0;
const LOG_BEEP_DEBOUNCE_MS = 1500;

/**
 * Plays the audio beep ONLY when called from an active log view when one of its
 * streamed containers disappears, respecting the user's alert sound setting.
 */
export function playLogContainerGoneBeep(): void {
  try {
    const raw = localStorage.getItem("kermitt:alert-settings");
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed.enabled === false || parsed.actionSound === false) {
        return;
      }
    }
  } catch {}

  const now = Date.now();
  if (now - lastLogBeepTime < LOG_BEEP_DEBOUNCE_MS) {
    return;
  }
  lastLogBeepTime = now;
  playNotificationChime();
}

export function playNotificationChime(): void {
  try {
    const AudioContextClass = window.AudioContext || (window as any).webkitAudioContext;
    if (!AudioContextClass) return;

    if (!audioCtx) {
      audioCtx = new AudioContextClass();
    }

    if (audioCtx.state === "suspended") {
      audioCtx.resume();
    }

    const now = audioCtx.currentTime;

    // Two-tone bell chime: E5 (659.25 Hz) followed by A5 (880 Hz)
    const tones = [
      { freq: 659.25, start: 0, duration: 0.15 },
      { freq: 880.0, start: 0.12, duration: 0.35 },
    ];

    tones.forEach(({ freq, start, duration }) => {
      if (!audioCtx) return;
      const osc = audioCtx.createOscillator();
      const gain = audioCtx.createGain();

      osc.type = "sine";
      osc.frequency.setValueAtTime(freq, now + start);

      gain.gain.setValueAtTime(0, now + start);
      gain.gain.linearRampToValueAtTime(0.2, now + start + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + start + duration);

      osc.connect(gain);
      gain.connect(audioCtx.destination);

      osc.start(now + start);
      osc.stop(now + start + duration);
    });
  } catch (err) {
    console.warn("[AUDIO] Failed to play notification sound:", err);
  }
}
