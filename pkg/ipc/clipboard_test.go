package ipc

import (
	"errors"
	"testing"
)

func TestKubeBridge_CopyToClipboard_NoContext(t *testing.T) {
	bridge := NewKubeBridge(nil)
	err := bridge.CopyToClipboard("hello world")
	if err == nil {
		t.Fatalf("expected error when context is not initialized, got nil")
	}

	appErr, ok := errors.AsType[*AppError](err)
	if !ok {
		t.Fatalf("expected *AppError envelope, got %T", err)
	}
	if appErr.Code != ErrCodeInternalError {
		t.Errorf("expected error code %s, got %s", ErrCodeInternalError, appErr.Code)
	}
}
