// Package stepcut turns the steps a take produced into the shots a video is
// made of.
//
// The clip this replaces had a camera that followed the pointer and the clicks:
// measured on a real take, 96% of its frames were moving, and a video that
// reframes constantly is tiring to watch and hard to follow. A step is the unit
// a person follows, so a step is the unit here: one still crop for the whole of
// the action, a short pull back to the whole window for context, and a cut into
// the next step. Nothing moves inside a shot, so the picture is still except
// while it is deliberately travelling.
package stepcut

import "sort"

// Action is one thing the person did, as the guide named it.
type Action struct {
	N     int    // 1-based step number
	Title string // what the step says
	From  int64  // source ms the action begins
	To    int64  // source ms the action ends
	X, Y  int    // where the pointer was, in source pixels
	Rect  [4]int // the control's own rectangle, when the tree knew it
}

// Shot is one held crop of the source video.
type Shot struct {
	Step  int    // 0 for the context between steps
	Title string // empty for context
	From  int64  // source ms, inclusive
	To    int64  // source ms, exclusive
	Rect  [4]int // crop in source pixels
}

// Options tune the framing and the timing.
type Options struct {
	Pad      float64 // extra room around the control, as a fraction of its size
	MaxZoom  float64 // never crop tighter than the frame width divided by this
	MinWidth int     // and never tighter than this many source pixels wide
	// CardWidth is the card the crop is drawn into, in the clip's own pixels.
	// A crop narrower than the card is enlarged to fill it, and an enlarged
	// crop is soft in a way no screenshot shows. CardWidth is the budget the
	// cap below is measured against; zero means the caller has not said, and
	// nothing is capped.
	CardWidth int
	PullBack  int64 // ms spent easing from the crop back to the whole window
	Open      int64 // ms of the whole window before the first step
	Lead      int64 // ms of the action shown before it happens
	Tail      int64 // ms held after it
	// WindowFrom is the earliest source millisecond the clip may use: the
	// moment the take's own window came to the front. Everything before it is
	// another window - a console, an inbox, whatever happened to be there -
	// and a clip that opens on one of those is the defect people distrust
	// screen recorders for. Zero means the take has no evidence either way.
	WindowFrom int64
}

func (o *Options) defaults() {
	if o.Pad == 0 {
		o.Pad = 0.18
	}
	if o.MaxZoom == 0 {
		o.MaxZoom = 2.2
	}
	if o.MinWidth == 0 {
		o.MinWidth = 420
	}
	if o.PullBack == 0 {
		o.PullBack = 260
	}
	if o.Open == 0 {
		o.Open = 480
	}
	if o.Lead == 0 {
		o.Lead = 220
	}
	if o.Tail == 0 {
		o.Tail = 700
	}
}

// Build sequences the shots for one take. Actions must be in time order; the
// result is in time order and covers every millisecond between the first shot
// and the last, so a renderer can look a frame up without a special case.
func Build(actions []Action, vw, vh int, opt Options) []Shot {
	opt.defaults()
	if len(actions) == 0 || vw <= 0 || vh <= 0 {
		return nil
	}
	sorted := make([]Action, len(actions))
	copy(sorted, actions)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].From < sorted[j].From })

	whole := [4]int{0, 0, vw, vh}
	var shots []Shot
	// The video opens on the whole window: a clip that starts tight reads as a
	// piece cut off, and the first frame is the one a person uses to see what
	// they are looking at.
	prevEnd := sorted[0].From - opt.Open
	if prevEnd < opt.WindowFrom {
		prevEnd = opt.WindowFrom
	}
	if prevEnd < 0 {
		prevEnd = 0
	}
	for i, a := range sorted {
		from := a.From - opt.Lead
		if from < prevEnd {
			from = prevEnd
		}
		to := a.To + opt.Tail
		// Never run into the next step: a shot that swallows the next action
		// shows it in the wrong frame.
		if i+1 < len(sorted) {
			if next := sorted[i+1].From - opt.Lead - 120; next > from && next < to {
				to = next
			}
		}
		if to <= from {
			continue
		}
		// The context before this step, when there is room for it.
		if from > prevEnd {
			shots = append(shots, Shot{Step: 0, From: prevEnd, To: from, Rect: whole})
		}
		shots = append(shots, Shot{Step: a.N, Title: a.Title, From: from, To: to,
			Rect: Crop(a, vw, vh, opt)})
		prevEnd = to
	}
	return shots
}

// MaxUpscale is the most a step may be enlarged to fill its card.
//
// The card is the window at 1:1, so a crop of the whole window is drawn at
// exactly its own size; every zoom is an enlargement, and the question is only
// how much of one is worth it. At 2.3x the picture is visibly soft - that is
// the number this project's own README apologises for - and at 1.5x it reads as
// a push-in rather than as a blur. The real fix is capturing at a higher
// resolution so the zoom has pixels to spend; this is the bound until then, and
// it is a bound, not the answer.
const MaxUpscale = 1.5

// Crop is where one action is framed: the control's own rectangle when the
// accessibility tree knew it, otherwise a box around the pointer, padded, at
// the frame's own aspect ratio so nothing is stretched, and never tighter than
// the zoom limit.
func Crop(a Action, vw, vh int, opt Options) [4]int {
	opt.defaults()
	x, y, w, h := a.Rect[0], a.Rect[1], a.Rect[2], a.Rect[3]
	if w <= 0 || h <= 0 {
		// No control rectangle: frame the pointer with room to see what it is
		// pointing at, sized from the frame so it works at any resolution.
		w, h = vw/5, vh/5
		x, y = a.X-w/2, a.Y-h/2
	}
	// The pointer is part of the action even when it is outside the control.
	minX, minY := x, y
	maxX, maxY := x+w, y+h
	if a.X < minX {
		minX = a.X
	}
	if a.Y < minY {
		minY = a.Y
	}
	if a.X > maxX {
		maxX = a.X
	}
	if a.Y > maxY {
		maxY = a.Y
	}
	padX := int(float64(maxX-minX) * opt.Pad)
	padY := int(float64(maxY-minY) * opt.Pad)
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	cw, ch := maxX-minX+2*padX, maxY-minY+2*padY

	// The card is the frame's own shape, so the crop has to be too.
	aspect := float64(vw) / float64(vh)
	if float64(cw)/float64(ch) < aspect {
		cw = int(float64(ch) * aspect)
	} else {
		ch = int(float64(cw) / aspect)
	}
	// Never tighter than the zoom limit, and never wider than the frame.
	if cw < int(float64(vw)/opt.MaxZoom) {
		cw = int(float64(vw) / opt.MaxZoom)
		ch = int(float64(cw) / aspect)
	}
	// The card's pixel budget: a crop this narrow would be enlarged past
	// MaxUpscale to fill the card, so it is widened instead. Framing is traded
	// for sharpness, deliberately, because a soft step is the thing a person
	// notices and a slightly wider one is not.
	if opt.CardWidth > 0 {
		floor := int(float64(opt.CardWidth) / MaxUpscale)
		if cw < floor {
			cw = floor
			ch = int(float64(cw) / aspect)
		}
	}
	if cw < opt.MinWidth {
		cw = opt.MinWidth
		ch = int(float64(cw) / aspect)
	}
	if cw > vw {
		cw, ch = vw, vh
	}
	if ch > vh {
		ch = vh
		cw = int(float64(ch) * aspect)
	}
	x0 := cx - cw/2
	y0 := cy - ch/2
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x0+cw > vw {
		x0 = vw - cw
	}
	if y0+ch > vh {
		y0 = vh - ch
	}
	return [4]int{x0, y0, cw, ch}
}

// Start is where the video begins, in source milliseconds: the caller trims
// the capture to it, so the shots and the clip agree about the first frame.
func Start(shots []Shot) int64 {
	if len(shots) == 0 {
		return 0
	}
	return shots[0].From
}

// End is the last source millisecond the video covers.
func End(shots []Shot) int64 {
	if len(shots) == 0 {
		return 0
	}
	return shots[len(shots)-1].To
}

// At returns the shot covering a source time, and whether there is one.
func At(shots []Shot, ms int64) (Shot, bool) {
	i := sort.Search(len(shots), func(i int) bool { return shots[i].To > ms })
	if i >= len(shots) || shots[i].From > ms {
		return Shot{}, false
	}
	return shots[i], true
}
