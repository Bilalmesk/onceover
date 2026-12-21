package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/clock"
	"github.com/Bilalmesk/onceover/internal/demo"
	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/logline"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/redact"
	"github.com/Bilalmesk/onceover/internal/render"
	"github.com/Bilalmesk/onceover/internal/stepcut"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

// withheldRuns counts the typing runs whose text was not recorded, and says
// why, sorted so the line is the same on every run of the same take.
func withheldRuns(evs []model.Event) (int, string) {
	counts := map[string]int{}
	for _, e := range evs {
		if e.Type != "type" || !e.Sens {
			continue
		}
		why := e.SensWhy
		if why == "" {
			why = "unstated"
		}
		counts[why]++
	}
	if len(counts) == 0 {
		return 0, ""
	}
	total := 0
	reasons := make([]string, 0, len(counts))
	for why, n := range counts {
		total += n
		reasons = append(reasons, fmt.Sprintf("%s %d", why, n))
	}
	sort.Strings(reasons)
	return total, strings.Join(reasons, ", ")
}

// buildOptions are the choices a build takes.
type buildOptions struct {
	Title string
	App   string
	RTL   bool
	NoOCR bool
	Fast  bool
	Only  string // "", "clip", "guide", "demo"
	Quiet bool
	// Progress reports the stage and, for the clip, how many frames are done.
	// A build that cannot say where it is looks exactly like one that died.
	Progress func(stage string, done, total int)
	// Ctx stops the build when it is cancelled, so a build that has been
	// reported as timed out does not keep working behind the next one.
	Ctx context.Context
}

func (o *buildOptions) report(stage string, done, total int) {
	if o.Progress != nil {
		o.Progress(stage, done, total)
	}
	if !o.Quiet {
		if total > 0 {
			fmt.Printf("%s: %d of %d\n", stage, done, total)
		} else {
			fmt.Println(stage)
		}
	}
}

// buildTake runs the whole pipeline for one take directory: the clip, the
// guide and the walkthrough from the same capture. The window calls this, and
// so does the command line, so there is only one way a take is built.
func buildTake(dir string, o buildOptions) (int, error) {
	p, err := project.Open(dir)
	if err != nil {
		return 0, err
	}
	// A build starts only over a take whose events are on disk and not empty.
	// This is the cheap, deterministic check for the failure that cost a Windows
	// run: a take whose events were never written. Everything below reads them,
	// and a stage that fails deep inside is a worse way to find out.
	if len(p.Events) == 0 && o.Only != "clip" {
		return 0, fmt.Errorf("the take has nothing to build a guide from: %s", whyNoEvents(dir, p.Take.Start))
	}

	if !o.Quiet {
		fmt.Printf("take: %dx%d %dfps %.1fs, %d events\n", p.Take.Width, p.Take.Height,
			p.Take.FPS, p.DurationMs()/1000, len(p.Events))
		// When the take happened, and when this build is running, side by side.
		// A guide carries the take's own date, and printing both is how a date
		// that is a year out says which of the two is wrong.
		recorded := "no start time"
		if p.Take.Start > 0 {
			recorded = time.Unix(0, p.Take.Start*int64(time.Millisecond)).Local().Format("2 January 2006 15:04")
		}
		fmt.Printf("take: recorded %s (%d ms), building now %s\n",
			recorded, p.Take.Start, time.Now().Format("2 January 2006 15:04"))
		// A withheld run is a step with no text. Withholding is the right side
		// to fail on, but a rule that withholds too eagerly would become a take
		// full of unlabelled steps with nothing saying why, so the count and
		// the reason are printed beside the take they belong to.
		if n, why := withheldRuns(p.Events); n > 0 {
			fmt.Printf("withheld: %d typing run(s) not recorded (%s)\n", n, why)
		}
		// A stretch where the capture handed back the same frame is not a quiet
		// screen if something was being typed during it: it is a take whose
		// picture does not show what happened, and the guide and the clip made
		// from it will show a still. Say so beside the take rather than leaving
		// it to be found in the video.
		for _, st := range p.Take.Stalls {
			said := ""
			for _, e := range p.Events {
				if e.Type == "type" && e.End > st[0] && e.T < st[1] {
					said = fmt.Sprintf(", and a run of typing was going on through it (%.2fs to %.2fs)", float64(e.T-p.Take.Start)/1000, float64(e.End-p.Take.Start)/1000)
					break
				}
			}
			fmt.Printf("capture: the picture did not change for %.2fs from %.2fs%s\n",
				float64(st[1]-st[0])/1000, float64(st[0])/1000, said)
		}
	}

	// The capture has to be the size the take says it is. When a cut does not
	// reach the video, the frames are decoded at one size and drawn as another,
	// and the clip is a sheared or shrunken picture of the wrong thing. This is
	// the check that says so before a person opens the file.
	if err := verifySourceSize(p); err != nil {
		return 0, err
	}
	o.report("reading the capture", 0, 0)
	// The video is made of steps, so the timing of a step is decided here and
	// used for both the trim and the shots: the clip begins on the whole window
	// a beat before the first action, and each step holds its crop for the
	// action and a moment after it.
	stepOpt := stepcut.Options{Open: 480, Lead: 220, Tail: 700, PullBack: 260}
	// The clip never opens on a window that is not the take's. The take's own
	// events say when its window came to the front, and everything before that
	// is somebody else's screen.
	front, window, err := windowFront(p.Events)
	if err != nil {
		return 0, err
	}
	stepOpt.WindowFrom = front
	// The video's clock is not the event clock: the encoder starts writing a
	// little after the recorder starts counting, and on the Windows take it was
	// about 0.8 s behind. Every step's moment moves back by that much so the
	// shot lands on the click rather than after it. The start floor above is
	// The start floor is the same transition the offset is measured from, so
	// once it is measured the floor moves with it and lands exactly where the
	// window appeared - not a frame earlier. With no measurement the floor
	// stays at the event time used as a video time, which cuts later than the
	// window appeared: the conservative answer, and the one that cannot
	// reintroduce somebody else's screen.
	// A source that is present and cannot be read is a defect in this code, not
	// information: 0.1.2 printed "the source frames are not a shape this can
	// read", carried on with no correction, and shipped a feature that did
	// nothing. So it stops the build. The legitimate "nothing to measure" case
	// is different and is handled inside Measure, which returns no error when
	// there is simply no window change to find.
	//
	// The offset is measured at the first glyph of typing, not at the window
	// switch. The foreground-change event is stamped after the window has been
	// drawn - 76 and 277 ms late on two Windows takes - while every action
	// event on those takes agrees with the picture within a frame. Measuring at
	// the switch measured the notification, and every step was placed that much
	// early. A take with no typing cannot measure it and says so; the clip
	// check bounds it from the clicks instead, and a wrong zero there fails the
	// run rather than passing quietly.
	var off int64
	offWhy := "no typing in this take to measure it from"
	if start, field, ok := typingStart(p.Events); ok && p.Source() != "" {
		// The event is stamped in epoch milliseconds and the video's clock
		// starts at the take's own start: passing the epoch through was a seek
		// to 1.79 billion seconds and no frames at all.
		rel := start - p.Take.Start
		if rel < 0 {
			rel = 0
		}
		measured, found, cerr := clock.FromTyping(p.Source(), rel, p.Take.FPS, field)
		if cerr != nil {
			return 0, fmt.Errorf("clock: %w", cerr)
		}
		if found {
			off = measured
			offWhy = "measured at the first glyph of typing"
		} else {
			// Named, because a zero that stands for "the video did not show the
			// typing" and a zero that stands for "this take has no typing" are
			// different facts, and the check treats them differently.
			offWhy = "no glyph within a frame of the keystroke: this video did not show the typing"
		}
	}
	// Printed whether the build is quiet or not, and printed when it is zero:
	// the Windows proof builds quietly, and a number a check depends on cannot
	// be silent. Quiet is for the window's own progress, not for the facts the
	// proof is made of.
	fmt.Printf("clock: the offset is %d ms (%s)\n", off, offWhy)
	from := trimStart(firstTaskMs(p), float64(stepOpt.Open), float64(off), float64(front))
	// The floor above is a moment in the events, and a window that has not been
	// drawn yet is a black rectangle. On the Windows take the window had focus at
	// 0.8 s and was still black at 1.0 s, so a clip starting at that floor opened
	// on a window that was not there yet - the picture was right everywhere except
	// its first frames, which is the one place nobody looks until a check does.
	//
	// The source itself says when the window appeared, using the same threshold
	// the clock offset is measured with. It can only move the start later, never
	// earlier, so it cannot show a screen the floor was put there to hide, and it
	// stops at the moment the first step's picture is taken: a clip that began
	// after that would have cut the step it is a clip of.
	first := firstTaskMs(p) - float64(off)
	if from < first {
		drawn, derr := clock.Drawn(p.Source(), int64(from))
		if derr != nil {
			return 0, fmt.Errorf("clock: %w", derr)
		}
		if float64(drawn) > from && float64(drawn) <= first+float64(stepOpt.Tail) {
			if !o.Quiet {
				fmt.Printf("clip: the window had not drawn until %.1fs, so the clip begins there\n", float64(drawn)/1000)
			}
			from = float64(drawn)
		}
	}
	// The start must not be the frame before the window it is about. Drawn
	// above answers "when did the picture change after the start"; if that is
	// within two frames of the start, the frame being shown is the last of
	// something else and the clip would open on it. On run 50792553578 the clip
	// opened on the runner's console for exactly one frame this way, and the
	// check downstream caught it while the build said nothing.
	if p.Source() != "" && from > 0 {
		fps := p.Take.FPS
		if fps <= 0 {
			fps = 24
		}
		d, derr := clock.Drawn(p.Source(), int64(from)-1)
		if derr != nil {
			return 0, fmt.Errorf("clock: %w", derr)
		}
		if d > 0 && float64(d)-from < 2*1000/float64(fps) {
			fmt.Printf("clip: the picture at %.1fs is replaced at %.1fs, so the clip begins there\n",
				from/1000, float64(d)/1000)
			from = float64(d)
		}
	}
	tl := timeline.Build(p.Activity(), p.DurationMs(), timeline.Options{From: from})
	if !o.Quiet && from > 0 {
		fmt.Printf("clip: begins at %.1fs, the whole window before the first click\n", from/1000)
	}
	cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
	if !o.Quiet {
		fmt.Printf("timeline: %.1fs -> %.1fs (cut %.1fs)\n", tl.Duration/1000, tl.Total/1000, tl.Cut/1000)
	}

	// The steps come before the clip now, because the clip is made of them.
	if o.Title == "" {
		o.Title = titleFromEvents(p)
	}
	if !o.NoOCR {
		if _, err := exec.LookPath("tesseract"); err != nil {
			o.report("no tesseract on this machine: steps will be labelled generically", 0, 0)
		}
	}
	steps, err := guide.Derive(p, cam, tl, guide.Options{
		OCR: !o.NoOCR, RTL: o.RTL, Title: o.Title, AppName: o.App, ClockMs: off,
	})
	if err != nil {
		return 0, fmt.Errorf("guide: %w", err)
	}
	// The take derived the steps; a person may have said them differently. Their
	// words and their order win, and the geometry stays the take's, because the
	// frames happened once.
	if saved, err := guide.LoadSteps(p); err == nil && len(saved) > 0 {
		if edited := guide.ApplyEdits(steps, saved); len(edited) > 0 {
			if !o.Quiet {
				fmt.Printf("steps: %d from the take, %d as the person left them\n", len(steps), len(edited))
			}
			steps = edited
		}
	}
	if err := guide.SaveSteps(p, steps); err != nil {
		return 0, fmt.Errorf("steps: %w", err)
	}
	shots := stepcut.Build(shiftActions(stepActions(steps, p.Events), off), p.Take.Width, p.Take.Height, stepOpt)
	// Where each step's moment lands in the source, printed whether the build
	// is quiet or not: the proof reads these against the frames to check that
	// the clock correction put the step on the action rather than near it.
	for _, st := range steps {
		if st.Out < 0 {
			continue
		}
		fmt.Printf("clock: step %d sits at source %.0f ms (event %d, offset %d ms)\n",
			st.N, tl.Src(st.Out), st.T, off)
	}
	if !o.Quiet && len(shots) > 0 {
		held := 0
		for _, sh := range shots {
			if sh.Step > 0 {
				held++
			}
		}
		fmt.Printf("video: %d steps, %d shots, begins at %.1fs\n", held, len(shots), float64(stepcut.Start(shots))/1000)
		{
			cut := front - stepcut.Start(shots)
			if cut < 0 {
				cut = 0
			}
			if front > 0 {
				fmt.Printf("clip: the window is %q from %.1fs; %d ms before it was cut\n",
					window, float64(front)/1000, cut)
			}
		}
	}

	if o.Only == "" || o.Only == "clip" {
		o.report("rendering the clip", 0, 0)
		ro := render.Options{Out: p.Out("clip.mp4"), Fast: o.Fast, Ctx: o.Ctx,
			OnFrame: func(done, total int) { o.report("rendering the clip", done, total) },
			OnStage: func(stage string) { o.report(stage, 0, 0) }}
		// The output follows the window's shape. A 16:9 canvas around a window
		// that is not 16:9 is bars on both sides: the card is there to make the
		// capture look like a piece of work rather than a screen recording, not
		// to waste a quarter of the frame. A big window still gets 1080p.
		ro.W, ro.H = clipSize(p.Take.Width, p.Take.Height)
		ro.Shots, ro.StepTotal = shots, len(steps)
		// Stretches where another window was in front, converted into the
		// picture's clock the same way every other event time is.
		// Only when the take knows which window it is about: with no name there
		// is nothing to compare against, and masking on a guess would cover the
		// task itself.
		if window != "" {
			for _, sp := range awaySpans(p.Events, window, int64(p.Take.Start)+int64(p.Take.DurationM)) {
				ro.Away = append(ro.Away, [2]int64{sp[0] - off, sp[1] - off})
			}
		}
		cx, cy, cw, ch := render.CardGeometry(p.Take.Width, p.Take.Height, ro.W, ro.H, 30)
		// Printed whether the build is quiet or not. The run reads this line to
		// check the clip against the take, and a fact a check depends on cannot
		// be silent: quiet is for the window's own progress, not for the
		// numbers the proof is made of.
		fmt.Println(logline.Card(p.Take.Width, p.Take.Height, cw, ch, cx, cy, ro.W, ro.H))
		st, err := render.Clip(p, cam, tl, redact.Spans(p.Events), ro)
		if err != nil {
			return 0, fmt.Errorf("clip: %w", err)
		}
		if !o.Quiet {
			fmt.Printf("clip: %d frames, %.1fs\n", st.Frames, st.Seconds)
		}
		// A person is told what was covered rather than left to wonder why the
		// window went blank: how many frames, and for how long.
		if st.Masked > 0 {
			per := 0.0
			if st.Frames > 0 {
				per = st.Seconds / float64(st.Frames)
			}
			fmt.Printf("masked: %d frames (%.1fs) where another window was in front\n",
				st.Masked, float64(st.Masked)*per)
		}
		// A short loop of one step, for the place a video will not play: the top
		// of a README, a ticket, a chat. Cut from the finished clip so the
		// picture shows what the clip shows - the same crop, the same caption.
		// Failing here does not fail the build: the clip and the guide are the
		// product, and this is the picture of it.
		if from, length := previewWindow(steps, st.Seconds); length > 0 {
			o.report("cutting the short loop", 0, 0)
			err := stepcut.Gif(p.Out("clip.mp4"), p.Out("preview.gif"),
				stepcut.GifOptions{From: from, Length: length})
			if err != nil {
				fmt.Println("preview.gif:", err)
			} else if !o.Quiet {
				fmt.Printf("preview.gif: %.1fs from %.1fs\n", length, from)
			}
		}
	}

	if o.Only == "" || o.Only == "guide" {
		if err := guide.HTML(p, steps, guide.Options{RTL: o.RTL, Title: o.Title, AppName: o.App}, p.Out("guide.html")); err != nil {
			return 0, fmt.Errorf("guide html: %w", err)
		}
		// The same steps as text, for the place a person already writes: the
		// pictures stay in guide/ beside it, so the folder moves in one piece.
		if err := guide.Markdown(p, steps, guide.Options{Title: o.Title}, p.Out("guide.md")); err != nil {
			return 0, fmt.Errorf("guide markdown: %w", err)
		}
	}
	if o.Only == "" || o.Only == "demo" {
		o.report("writing the walkthrough", 0, 0)
		inside, err := demo.HTML(p, steps, guide.Options{Title: o.Title}, p.Out("demo.html"))
		if err != nil {
			return 0, fmt.Errorf("demo html: %w", err)
		}
		// Said out loud, because the person is about to send this file and the
		// page can only warn the person who opens it afterwards.
		if !o.Quiet {
			if inside {
				fmt.Println("walkthrough: one file, the clip inside it")
			} else {
				fmt.Println("walkthrough: the clip is too big to go inside, so the page says it travels beside it as clip.mp4")
			}
		}
	}
	o.report("finished", 0, 0)
	return len(steps), nil
}

// previewWindow picks the moment for the short loop: the step whose frame is
// held longest, because a loop of a held frame shows a step happening and a
// loop of a moving one shows a camera. It stays clear of the cut at either end
// and of the last second of the clip, and never asks for more than it has.
func previewWindow(steps []guide.Step, clipSeconds float64) (from, length float64) {
	if len(steps) == 0 || clipSeconds <= 0 {
		return 0, 0
	}
	const longest = 2.2
	best, bestGap := -1, 0.0
	for i, s := range steps {
		end := clipSeconds * 1000
		if i+1 < len(steps) {
			end = float64(steps[i+1].Out)
		}
		gap := end - float64(s.Out)
		if gap > bestGap {
			best, bestGap = i, gap
		}
	}
	if best < 0 {
		return 0, 0
	}
	start := float64(steps[best].Out)/1000 + 0.15
	length = longest
	if room := clipSeconds - start - 0.1; room < length {
		length = room
	}
	if length < 0.8 {
		return 0, 0
	}
	return start, length
}

// clipSize is the finished clip's size: the capture at its own pixels with a
// margin around it. Upscaling a capture adds nothing but softness, so the card
// is 1:1 unless the window is bigger than a 1080p frame, in which case it is
// scaled down to fit one.
func clipSize(vw, vh int) (int, int) {
	const pad, maxW, maxH = 30, 1920, 1080
	if vw <= 0 || vh <= 0 {
		return 1600, 900
	}
	cw, ch := vw, vh
	if cw > maxW || ch > maxH {
		s := math.Min(float64(maxW)/float64(vw), float64(maxH)/float64(vh))
		cw = int(math.Round(float64(vw) * s))
		ch = int(math.Round(float64(vh) * s))
	}
	cw &^= 1
	ch &^= 1
	return cw + 2*pad, ch + 2*pad
}

// stepActions is what the video needs to know about each step: when it starts,
// when the action ends, where the pointer was and, when the accessibility tree
// knew it, the control's own rectangle to frame it by.
// typingStart is the moment the first run of typing began, and the field it
// went into, from a take that stamps where its runs began.
//
// A take recorded before that fix puts a type event's T at the last keystroke
// and carries no End, and its T is not a moment the picture can be measured
// against: the glyph is long gone by then. Those takes measure nothing, which
// is why this returns false rather than guessing.
func typingStart(events []model.Event) (int64, []int, bool) {
	for _, e := range events {
		if e.Type != "type" || e.End == 0 {
			continue
		}
		start := e.T
		if e.Start != 0 {
			start = e.Start
		}
		return start, e.Field, true
	}
	return 0, nil, false
}

// shiftActions moves every action back by the measured clock offset, so an
// action stamped at the moment of the click is looked for at the frame the
// click is actually on. internal/clock measures the offset as event time minus
// video time, so the frame showing an event stamped t is the one at t-off.
// trimStart is where the clip begins, in the picture's own clock.
//
// Three of these numbers are event times - the first action and the moment the
// take's window came to the front - and one is the offset that converts an
// event time into a source time. Comparing the window's event time against a
// trim in source milliseconds is what let a clip open on the previous window:
// the floor was 1.2 s in the events' clock, the picture at 1.2 s was still the
// console, and the comparison thought it had been generous. Every event time
// becomes a source time before anything is compared.
//
// The timeline starts where the clip does. Cutting the clip but not the
// timeline would leave the two disagreeing about which second is which.
func trimStart(firstTask, open, off, front float64) float64 {
	from := firstTask - open - off
	if front > 0 {
		if floor := front - off; floor > from {
			from = floor
		}
	}
	if from < 0 {
		from = 0
	}
	return from
}

func shiftActions(acts []stepcut.Action, off int64) []stepcut.Action {
	if off == 0 {
		return acts
	}
	out := make([]stepcut.Action, len(acts))
	copy(out, acts)
	for i := range out {
		out[i].From -= off
		out[i].To -= off
		if out[i].From < 0 {
			out[i].From = 0
		}
		if out[i].To < 0 {
			out[i].To = 0
		}
	}
	return out
}

func stepActions(steps []guide.Step, evs []model.Event) []stepcut.Action {
	out := make([]stepcut.Action, 0, len(steps))
	for i, st := range steps {
		// A typing step lasts as long as the typing did. T is where the run
		// began, so holding only 120 ms past it pulls the camera back in the
		// middle of the word.
		end := st.T + 120
		if st.End > st.T {
			end = st.End + 120
		}
		next := st.T + 4000
		if i+1 < len(steps) {
			next = steps[i+1].T
		}
		for _, e := range evs {
			if e.T <= st.T || e.T > next {
				continue
			}
			if e.Type != "key" && e.Type != "type" {
				continue
			}
			if absInt(e.X-st.Click[0]) > 8 || absInt(e.Y-st.Click[1]) > 8 {
				continue
			}
			if e.T > end {
				end = e.T
			}
		}
		if end > next {
			end = next
		}
		a := stepcut.Action{N: st.N, Title: st.Title, From: st.T, To: end,
			X: st.Click[0], Y: st.Click[1]}
		if st.Control[2] > 0 {
			a.Rect = st.Control
		}
		out = append(out, a)
	}
	return out
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// verifySourceSize decodes one frame of the capture and compares its size with
// the take's own numbers.
func verifySourceSize(p *project.Project) error {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil // no decoder here; that is a different failure
	}
	out, err := exec.Command(ff, "-v", "error", "-i", p.Source(), "-frames:v", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil {
		return fmt.Errorf("reading the capture %s: %w", p.Source(), err)
	}
	want := p.Take.Width * p.Take.Height * 3
	if len(out) != want {
		return fmt.Errorf("the capture is not the size the take says: one frame is %d bytes, "+
			"and %dx%d would be %d - the cut did not reach the video", len(out), p.Take.Width, p.Take.Height, want)
	}
	return nil
}

// firstTaskMs is when the person first did something, in source milliseconds:
// the first click, or failing that the first thing that happened at all.
func firstTaskMs(p *project.Project) float64 {
	first := -1.0
	for _, e := range p.Events {
		if e.Type == "click" && !e.Drop {
			if first < 0 || float64(e.T) < first {
				first = float64(e.T)
			}
		}
	}
	if first >= 0 {
		return first
	}
	for _, e := range p.Events {
		if e.Type == "type" || e.Type == "key" {
			if first < 0 || float64(e.T) < first {
				first = float64(e.T)
			}
		}
	}
	if first < 0 {
		return 0
	}
	return first
}

// whyNoEvents says which of the two reasons a take has no usable events, so the
// message does not blame the wrong one: nothing was written, or what was
// written falls outside the take's own time window.
func whyNoEvents(dir string, start int64) string {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return "no events.jsonl in " + dir
	}
	defer f.Close()
	raw := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			raw++
		}
	}
	if raw == 0 {
		return "events.jsonl is empty"
	}
	return fmt.Sprintf("%d events on disk, none inside the take's window (start %d ms)", raw, start)
}

// titleFromEvents names a take after the application it was recorded in: the
// window title that appears most often in the capture, with the document part
// trimmed off. It is a fallback, not a guess: with no window titles at all it
// says nothing rather than inventing a name.
func titleFromEvents(p *project.Project) string {
	counts := map[string]int{}
	for _, e := range p.Events {
		t := strings.TrimSpace(e.Title)
		if t == "" {
			continue
		}
		// "Untitled - Notepad" and "invoice.txt - Notepad" are both Notepad.
		if i := strings.LastIndex(t, " - "); i >= 0 {
			t = strings.TrimSpace(t[i+3:])
		}
		counts[t]++
	}
	best, n := "", 0
	for t, c := range counts {
		if c > n || (c == n && t < best) {
			best, n = t, c
		}
	}
	if best == "" {
		return ""
	}
	return "How to use " + best
}
