//go:build windows

package main

import (
	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/window"
)

// While a task is being recorded, this window is out of the way: minimised, so
// it is not in the picture and not on top of the thing being taught.
func appGetOutOfTheWay() { window.GetOutOfTheWay() }

// appComeBack brings the window back once the take is over.
func appComeBack() { window.ComeBack() }

// appShowRecordingNotice puts the recording icon in the notification area,
// which is the only thing still on screen while this window is minimised. It
// says the stop key when it appears and keeps it in the tooltip, and its menu
// stops the recording, so ending a take is never something a person has to
// remember.
func appShowRecordingNotice(onStop func()) {
	window.ShowTrayNotice(events.StopKeyHint, onStop)
}

func appHideRecordingNotice() { window.HideTrayNotice() }
