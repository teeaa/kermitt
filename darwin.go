//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework UniformTypeIdentifiers -framework Cocoa
#import <Cocoa/Cocoa.h>

static int titleBarHeight(void) {
	return [NSWindow frameRectForContentRect:NSMakeRect(0, 0, 100, 100) styleMask:NSWindowStyleMaskTitled].size.height - 100;
}
*/
import "C"

func init() {
	titleBarHeight = func() int { return int(C.titleBarHeight()) }
}
