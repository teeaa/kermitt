export function EventsEmit(eventName: string, ...data: any): Promise<boolean>;
export function EventsOn(eventName: string, callback: (...data: any) => void): () => void;
export function EventsOnMultiple(eventName: string, callback: (...data: any) => void, maxCallbacks: number): () => void;
export function EventsOnce(eventName: string, callback: (...data: any) => void): () => void;
export function EventsOff(...eventName: string[]): void;
export function EventsOffAll(): void;
export function BrowserOpenURL(url: string): Promise<void>;
export function ClipboardGetText(): Promise<string>;
export function ClipboardSetText(text: string): Promise<void>;