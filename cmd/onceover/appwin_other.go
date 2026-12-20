//go:build !windows

package main

// There is no window to move out of the way on this platform.
func appGetOutOfTheWay() {}

func appComeBack() {}
