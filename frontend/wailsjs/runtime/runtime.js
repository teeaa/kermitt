// @ts-check
import { Events, Browser, Clipboard } from '@wailsio/runtime';

/**
 * EventsOn registers a listener for the given event name.
 * Adapts Wails v3 event delivery (event.data) to the callback signature.
 * Returns an unregister function.
 */
export function EventsOn(eventName, callback) {
  return Events.On(eventName, (ev) => {
    callback(ev?.data);
  });
}

/**
 * EventsOnce registers a one-time listener for the given event name.
 */
export function EventsOnce(eventName, callback) {
  return Events.Once(eventName, (ev) => {
    callback(ev?.data);
  });
}

/**
 * EventsOnMultiple registers a listener that triggers at most maxCallbacks times.
 */
export function EventsOnMultiple(eventName, callback, maxCallbacks) {
  return Events.OnMultiple(eventName, (ev) => {
    callback(ev?.data);
  }, maxCallbacks);
}

/**
 * EventsEmit dispatches an event to the backend and other windows.
 */
export function EventsEmit(eventName, ...args) {
  const data = args.length === 1 ? args[0] : args.length > 1 ? args : undefined;
  return Events.Emit(eventName, data);
}

/**
 * EventsOff unregisters listeners for the given event names.
 */
export function EventsOff(...eventNames) {
  return Events.Off(...eventNames);
}

/**
 * EventsOffAll unregisters all listeners.
 */
export function EventsOffAll() {
  return Events.OffAll();
}

/**
 * BrowserOpenURL opens an external URL in the default system browser.
 */
export function BrowserOpenURL(url) {
  return Browser.OpenURL(url);
}

/**
 * ClipboardSetText copies text to the system clipboard.
 */
export function ClipboardSetText(text) {
  return Clipboard.SetText(text);
}

/**
 * ClipboardGetText returns text currently on the clipboard.
 */
export function ClipboardGetText() {
  return Clipboard.Text();
}