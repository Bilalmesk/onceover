//go:build !windows

package main

// There is no window to move out of the way on this platform.
func appGetOutOfTheWay() {}

func appComeBack() {}

// There is no notification area to put a notice in on this platform.
func appShowRecordingNotice(onStop func()) {}

func appHideRecordingNotice() {}
