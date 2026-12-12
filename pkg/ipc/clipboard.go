package ipc

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// CopyToClipboard copies text to the native system clipboard using Wails runtime.
func (b *KubeBridge) CopyToClipboard(text string) error {
	app := application.Get()
	if app == nil || app.Clipboard == nil {
		return NewAppError(ErrCodeInternalError, "Wails application not initialized", "", false)
	}

	if !app.Clipboard.SetText(text) {
		return NewAppError(ErrCodeInternalError, "Failed to copy to clipboard", "", false)
	}
	return nil
}
