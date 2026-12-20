//go:build windows

package main

import "github.com/Bilalmesk/onceover/internal/window"

// While a task is being recorded, this window is out of the way: minimised, so
// it is not in the picture and not on top of the thing being taught.
func appGetOutOfTheWay() { window.GetOutOfTheWay() }

// appComeBack brings the window back once the take is over.
func appComeBack() { window.ComeBack() }
