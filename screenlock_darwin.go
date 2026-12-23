package main

/*
#cgo LDFLAGS: -framework Foundation
#include <stdbool.h>
void observeScreenLock(void);
*/
import "C"

var onScreenLockChanged func(locked bool)

// watchScreenLock calls onChange when the user locks or unlocks the screen. Wails v3.1.0 has events for
// this but doesn't send them on desktop. Call it once, from the main goroutine before the app runs.
func watchScreenLock(onChange func(locked bool)) {
	onScreenLockChanged = onChange
	C.observeScreenLock()
}

//export screenLockChanged
func screenLockChanged(locked C.bool) {
	onScreenLockChanged(bool(locked))
}
