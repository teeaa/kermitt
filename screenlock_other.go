//go:build !darwin

package main

// watchScreenLock does nothing here: Wails v3.1.0 doesn't report screen locks on Windows and Linux.
func watchScreenLock(func(locked bool)) {}
