// Package guide turns the same capture into a written step-by-step guide: one
// screenshot per step, cropped to what matters, the control it touched
// outlined, and a line of text read from the screen itself.
package guide

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/render"
	"github.com/Bilalmesk/onceover/internal/timeline"
	"github.com/Bilalmesk/onceover/internal/window"
)

// Step is one thing the person did.
type Step struct {
	N      int
	T      int64   // source ms of the action
	Shot   int64   // source ms the screenshot was taken
	Out    float64 // ms into the clip, -1 if it was cut
	Kind   string  // click | type
	Title  string
	Detail string
	Image  string // file name inside the guide folder
	Click  [2]int
	Crop   [4]int // x,y,w,h in source pixels
	// Control is the rectangle of the thing that was clicked, in source pixels,
	// when the accessibility tree or the field knew it. It is what a video
	// frames a step by; Crop is what the picture shows, which is wider.
	Control [4]int
	// End is when the typing of this step stopped, for a step that is typing.
	// T is where it began; the clip holds the frame from one to the other.
	End    int64
	Target [4]int // the outlined control, in crop pixels
	Plain  string // the same picture without the outline, for the walkthrough
	Hot    [4]float64
}

// Options tune the guide.
type Options struct {
	Accent  color.RGBA
	RTL     bool
	Title   string
	AppName string
	OCR     bool
	// ClockMs is the offset internal/clock measured: event time minus video
	// time. The frame showing an event stamped t is therefore the one at source
	// t-ClockMs, which is where a step's moment has to be looked up. Without it
	// the steps are looked up at the uncorrected event time, the trim and the
	// lookup cancel, and the correction does nothing - v0.1.6 shipped that, and
	// the proof read the same source frame under a step's moment at every
	// offset.
	ClockMs int64
}

func (o *Options) defaults() {
	if o.Accent == (color.RGBA{}) {
		o.Accent = color.RGBA{79, 70, 229, 255}
	}
	if o.Title == "" {
		o.Title = "Step-by-step guide"
	}
}

type action struct {
	t     int64
	kind  string
	x, y  int
	text  string
	sens  bool
	field []int
	// name and rect are what the control called itself, and where it said it
	// was, when it was clicked. They come from the accessibility tree at record
	// time, which is where a button's own words come from.
	name string
	rect []int
	// end is when the typing of this step stopped, for a step that is typing:
	// the guide shows the value that was entered, so its picture is taken after
	// the run rather than a fixed moment into it.
	end int64
}

// actions folds clicks and the typing that follows them into single steps.
func actions(evs []model.Event) []action {
	var acts []action
	var lastClick *action
	for _, e := range evs {
		switch e.Type {
		case "click":
			if lastClick != nil && e.T-lastClick.t < 450 && abs(e.X-lastClick.x) < 6 && abs(e.Y-lastClick.y) < 6 {
				continue // double click is one action
			}
			acts = append(acts, action{t: e.T, kind: "click", x: e.X, y: e.Y, name: window.MenuLabel(e.Name), rect: e.Rect})
			lastClick = &acts[len(acts)-1]
		case "type":
			if lastClick != nil && e.T-lastClick.t < 2000 && abs(e.X-lastClick.x) < 80 && abs(e.Y-lastClick.y) < 60 {
				lastClick.kind = "type"
				lastClick.text = e.Text
				lastClick.sens = e.Sens
				lastClick.field = e.Field
				if e.Name != "" {
					lastClick.name = window.MenuLabel(e.Name)
				}
				if len(e.Rect) == 4 {
					lastClick.rect = e.Rect
				}
				lastClick.t = e.T
				lastClick.end = e.End
				continue
			}
			acts = append(acts, action{t: e.T, kind: "type", x: e.X, y: e.Y, text: e.Text, sens: e.Sens, field: e.Field, name: e.Name, rect: e.Rect, end: e.End})
			lastClick = &acts[len(acts)-1]
		}
	}
	return acts
}

// Derive builds the step list, with a screenshot for each.
func Derive(p *project.Project, cam *camera.Cam, tl *timeline.Map, o Options) ([]Step, error) {
	o.defaults()
	acts := actions(p.Events)
	vw, vh := p.Take.Width, p.Take.Height
	dir := p.Out("guide")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	var steps []Step
	for i, a := range acts {
		// A click is shown as it was when the person clicked, before the screen
		// reacted: that is the state a reader has to recognise. Typing is shown
		// after, so the guide shows the text that was entered.
		var shot int64
		if a.kind == "type" {
			// After the last keystroke: a run is as long as the person typed,
			// and a picture taken 480 ms into a two-second value shows the
			// first two characters of the word the step is named after.
			shot = a.t + 480
			if a.end > a.t {
				shot = a.end + 480
			}
		} else {
			shot = a.t - 140
		}
		if shot < 0 {
			shot = 0
		}
		if i+1 < len(acts) {
			if next := acts[i+1].t - 60; next < shot {
				shot = next
			}
		}
		frame, err := render.ExtractFrame(p, float64(shot))
		if err != nil {
			return nil, err
		}

		st := Step{N: i + 1, T: a.t, End: a.end, Shot: shot, Kind: a.kind, Click: [2]int{a.x, a.y},
			Out: tl.Out(float64(a.t) - float64(o.ClockMs))}

		// Crop: a window around the control, at native resolution.
		cw, ch := 1040, 560
		if a.kind == "type" && len(a.field) == 4 {
			cw = maxInt(a.field[2]+380, 900)
			ch = 460
		}
		cx, cy := a.x, a.y-40
		x0 := clampInt(cx-cw/2, 0, vw-cw)
		y0 := clampInt(cy-ch/2, 0, vh-ch)
		if cw > vw {
			cw, x0 = vw, 0
		}
		if ch > vh {
			ch, y0 = vh, 0
		}
		crop := image.Rect(x0, y0, x0+cw, y0+ch)
		st.Crop = [4]int{x0, y0, cw, ch}
		switch {
		case len(a.rect) == 4 && a.rect[2] > 0:
			st.Control = [4]int{a.rect[0], a.rect[1], a.rect[2], a.rect[3]}
		case len(a.field) == 4 && a.field[2] > 0:
			st.Control = [4]int{a.field[0], a.field[1], a.field[2], a.field[3]}
		}

		shotImg := cropRGBA(frame, crop)

		// Read the control's own label off the screen.
		label := Label{}
		if o.OCR {
			label = readLabel(shotImg, image.Pt(a.x-x0, a.y-y0))
		}
		switch a.kind {
		case "click":
			switch {
			case a.name != "":
				st.Title = `Click "` + a.name + `"`
			case label.Text != "":
				st.Title = `Click "` + label.Text + `"`
			case windowName(p, a) != "":
				st.Title = "Click in " + windowName(p, a)
			default:
				// No name anywhere: say what was done, not "click here".
				st.Title = "Click on the screen"
			}
		case "type":
			// The keyboard cannot always say what was typed: a session with no
			// keyboard layout decodes no characters at all. The field itself
			// always knows, and the field is what the reader will see, so read
			// it back off the screen when the keystrokes gave us nothing.
			if a.text == "" && !a.sens && len(a.field) == 4 {
				a.text = readFieldText(shotImg, image.Rect(
					a.field[0]-x0, a.field[1]-y0,
					a.field[0]-x0+a.field[2], a.field[1]-y0+a.field[3]))
			}
			if a.sens {
				st.Title = "Type the private value"
				st.Detail = "Hidden automatically"
			} else if a.text != "" {
				st.Title = `Type "` + a.text + `"`
				if label.Above != "" {
					st.Detail = label.Above + " field"
				}
			} else {
				st.Title = "Type in the field"
				if label.Above != "" {
					st.Detail = label.Above + " field"
				}
			}
		}

		// Outline the control: the OCR line if we found one, else the field.
		var target image.Rectangle
		switch {
		case len(a.rect) == 4 && a.rect[2] > 4 && a.rect[3] > 4:
			target = image.Rect(a.rect[0]-x0, a.rect[1]-y0, a.rect[0]-x0+a.rect[2], a.rect[1]-y0+a.rect[3])
		case a.kind == "type" && len(a.field) == 4:
			target = image.Rect(a.field[0]-x0, a.field[1]-y0, a.field[0]-x0+a.field[2], a.field[1]-y0+a.field[3])
		case !label.Box.Empty():
			target = label.Box
		default:
			target = image.Rect(a.x-x0-90, a.y-y0-24, a.x-x0+90, a.y-y0+24)
		}
		target = target.Inset(-8).Intersect(shotImg.Bounds())
		st.Target = [4]int{target.Min.X, target.Min.Y, target.Dx(), target.Dy()}
		st.Hot = [4]float64{
			float64(target.Min.X) / float64(cw), float64(target.Min.Y) / float64(ch),
			float64(target.Dx()) / float64(cw), float64(target.Dy()) / float64(ch),
		}

		if a.sens {
			// Blur the whole field, not just the text run - and when there is no
			// field to blur, blur the picture. A run can be withheld because the
			// tree named no control at all, and in that case there is no
			// rectangle: guessing one would leave the text that was withheld
			// visible in the guide, which is the one outcome the rule exists to
			// prevent. The old code indexed a.field[0] unconditionally and
			// panicked on exactly that take.
			// A rectangle with no width or height is no rectangle: every other
			// branch in this file asks for a.field[2] > 0 as well, and a
			// withheld run carrying [x, y, 0, 0] would otherwise blur a
			// four-pixel box and leave the picture readable.
			if len(a.field) == 4 && a.field[2] > 0 && a.field[3] > 0 {
				r := image.Rect(a.field[0]-x0-6, a.field[1]-y0-6, a.field[0]-x0+a.field[2]+6, a.field[1]-y0+a.field[3]+6)
				blurRegion(shotImg, r.Inset(-4).Intersect(shotImg.Bounds()))
			} else {
				blurRegion(shotImg, shotImg.Bounds())
			}
		}
		// The walkthrough gets the same picture without the outline and the
		// badge: it draws its own highlight, and two boxes on one control read
		// as two selections rather than one thing being pointed at.
		plain := fmt.Sprintf("shot-%02d.png", i+1)
		if err := render.SavePNG(filepath.Join(dir, plain), cloneRGBA(shotImg)); err != nil {
			return nil, err
		}

		annotate(shotImg, target, i+1, o.Accent)

		name := fmt.Sprintf("step-%02d.png", i+1)
		if err := render.SavePNG(filepath.Join(dir, name), shotImg); err != nil {
			return nil, err
		}
		st.Image = name
		st.Plain = plain
		steps = append(steps, st)
	}
	return steps, nil
}

// cloneRGBA copies an image, so one of them can be annotated and the other
// kept as it was captured.
func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func cropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+r.Dx()*4], src.Pix[(r.Min.Y+y)*src.Stride+r.Min.X*4:])
	}
	return dst
}

// annotate dims everything outside the control, outlines it, and stamps the
// step number.
func annotate(img *image.RGBA, r image.Rectangle, n int, accent color.RGBA) {
	r = r.Intersect(img.Bounds())
	const radius = 8
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if insideRound(r, x, y, radius) {
				continue
			}
			i := y*img.Stride + x*4
			for c := 0; c < 3; c++ {
				img.Pix[i+c] = uint8(float64(img.Pix[i+c]) * 0.74)
			}
		}
	}
	strokeRound(img, r, radius, accent, 2.4)
	// Badge on the top-left corner of the control, pulled inside the frame when
	// the control is near an edge: a marker that is cut in half reads as a
	// rendering fault rather than as a marker.
	const badge = 15
	cx, cy := r.Min.X+2, r.Min.Y-2
	if cy-badge < b.Min.Y {
		// No room above: sit inside the control's top edge instead.
		cy = r.Min.Y + badge + 4
	}
	cx = clampInt(cx, b.Min.X+badge+2, b.Max.X-badge-2)
	cy = clampInt(cy, b.Min.Y+badge+2, b.Max.Y-badge-2)
	disc(img, cx, cy, badge, accent)
	digits(img, cx-6, cy-8, n, color.RGBA{255, 255, 255, 255}, 2)
}

func insideRound(r image.Rectangle, x, y, radius int) bool {
	if !image.Pt(x, y).In(r) {
		return false
	}
	rf := float64(radius)
	px, py := float64(x)+0.5, float64(y)+0.5
	w, h := float64(r.Dx()), float64(r.Dy())
	if (px < float64(r.Min.X)+rf || px > float64(r.Max.X)-rf) && (py < float64(r.Min.Y)+rf || py > float64(r.Max.Y)-rf) {
		cx := clampF(px, float64(r.Min.X)+rf, float64(r.Max.X)-rf)
		cy := clampF(py, float64(r.Min.Y)+rf, float64(r.Max.Y)-rf)
		_ = w
		_ = h
		return dist(px-cx, py-cy) <= rf
	}
	return true
}

func strokeRound(img *image.RGBA, r image.Rectangle, radius int, c color.RGBA, width float64) {
	b := img.Bounds()
	for y := maxInt(r.Min.Y-2, b.Min.Y); y < minInt(r.Max.Y+2, b.Max.Y); y++ {
		for x := maxInt(r.Min.X-2, b.Min.X); x < minInt(r.Max.X+2, b.Max.X); x++ {
			// Distance to the rounded-rect edge.
			d := edgeDist(r, radius, float64(x)+0.5, float64(y)+0.5)
			cov := clampF(width/2+0.5-d, 0, 1)
			if cov <= 0 {
				continue
			}
			blend(img, x, y, c, cov)
		}
	}
}

func edgeDist(r image.Rectangle, radius int, px, py float64) float64 {
	rf := float64(radius)
	x0, y0 := float64(r.Min.X)+1, float64(r.Min.Y)+1
	x1, y1 := float64(r.Max.X)-1, float64(r.Max.Y)-1
	cx := clampF(px, x0+rf, x1-rf)
	cy := clampF(py, y0+rf, y1-rf)
	if px >= x0+rf && px <= x1-rf {
		return minF(math.Abs(py-y0), math.Abs(py-y1))
	}
	if py >= y0+rf && py <= y1-rf {
		return minF(math.Abs(px-x0), math.Abs(px-x1))
	}
	return math.Abs(dist(px-cx, py-cy) - rf)
}

func disc(img *image.RGBA, cx, cy, radius int, c color.RGBA) {
	b := img.Bounds()
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			if !image.Pt(x, y).In(b) {
				continue
			}
			d := dist(float64(x-cx), float64(y-cy))
			cov := clampF(float64(radius)-d+0.5, 0, 1)
			if cov > 0 {
				blend(img, x, y, c, cov)
			}
		}
	}
}

func blend(img *image.RGBA, x, y int, c color.RGBA, cov float64) {
	i := y*img.Stride + x*4
	a := cov * float64(c.A) / 255
	ia := 1 - a
	img.Pix[i] = uint8(float64(img.Pix[i])*ia + float64(c.R)*a)
	img.Pix[i+1] = uint8(float64(img.Pix[i+1])*ia + float64(c.G)*a)
	img.Pix[i+2] = uint8(float64(img.Pix[i+2])*ia + float64(c.B)*a)
}

// digits draws a number with a 3x5 bitmap font, scaled.
func digits(img *image.RGBA, x, y, n int, c color.RGBA, scale int) {
	font := map[rune][5]string{
		'0': {"111", "101", "101", "101", "111"},
		'1': {"010", "110", "010", "010", "111"},
		'2': {"111", "001", "111", "100", "111"},
		'3': {"111", "001", "111", "001", "111"},
		'4': {"101", "101", "111", "001", "001"},
		'5': {"111", "100", "111", "001", "111"},
		'6': {"111", "100", "111", "101", "111"},
		'7': {"111", "001", "010", "010", "010"},
		'8': {"111", "101", "111", "101", "111"},
		'9': {"111", "101", "111", "001", "111"},
	}
	s := strconv.Itoa(n)
	px := x
	for _, r := range s {
		g, ok := font[r]
		if !ok {
			continue
		}
		for row := 0; row < 5; row++ {
			for col := 0; col < 3; col++ {
				if g[row][col] != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						xx, yy := px+col*scale+dx, y+row*scale+dy
						if xx >= 0 && yy >= 0 && xx < img.Rect.Dx() && yy < img.Rect.Dy() {
							blend(img, xx, yy, c, 1)
						}
					}
				}
			}
		}
		px += 4 * scale
	}
}

func blurRegion(img *image.RGBA, r image.Rectangle) {
	// Simple three-pass box blur over the region only.
	w, h := r.Dx(), r.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	tmp := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		copy(tmp.Pix[y*tmp.Stride:y*tmp.Stride+w*4], img.Pix[(r.Min.Y+y)*img.Stride+r.Min.X*4:])
	}
	const radius = 9
	for pass := 0; pass < 3; pass++ {
		boxH(tmp, radius)
		boxV(tmp, radius)
	}
	for y := 0; y < h; y++ {
		copy(img.Pix[(r.Min.Y+y)*img.Stride+r.Min.X*4:], tmp.Pix[y*tmp.Stride:y*tmp.Stride+w*4])
	}
}

func boxH(img *image.RGBA, radius int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	row := make([]uint8, w*4)
	for y := 0; y < h; y++ {
		p := img.Pix[y*img.Stride:]
		var sum [4]int
		for x := -radius; x <= radius; x++ {
			i := clampInt(x, 0, w-1) * 4
			for c := 0; c < 4; c++ {
				sum[c] += int(p[i+c])
			}
		}
		n := 2*radius + 1
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				row[x*4+c] = uint8(sum[c] / n)
			}
			add := clampInt(x+radius+1, 0, w-1) * 4
			rem := clampInt(x-radius, 0, w-1) * 4
			for c := 0; c < 4; c++ {
				sum[c] += int(p[add+c]) - int(p[rem+c])
			}
		}
		copy(p[:w*4], row)
	}
}

func boxV(img *image.RGBA, radius int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	col := make([]uint8, h*4)
	for x := 0; x < w; x++ {
		var sum [4]int
		for y := -radius; y <= radius; y++ {
			i := clampInt(y, 0, h-1)*img.Stride + x*4
			for c := 0; c < 4; c++ {
				sum[c] += int(img.Pix[i+c])
			}
		}
		n := 2*radius + 1
		for y := 0; y < h; y++ {
			for c := 0; c < 4; c++ {
				col[y*4+c] = uint8(sum[c] / n)
			}
			add := clampInt(y+radius+1, 0, h-1)*img.Stride + x*4
			rem := clampInt(y-radius, 0, h-1)*img.Stride + x*4
			for c := 0; c < 4; c++ {
				sum[c] += int(img.Pix[add+c]) - int(img.Pix[rem+c])
			}
		}
		for y := 0; y < h; y++ {
			copy(img.Pix[y*img.Stride+x*4:y*img.Stride+x*4+4], col[y*4:y*4+4])
		}
	}
}

// SaveSteps writes the step list next to the outputs, so the app can show a
// take without re-reading the pixels.
func SaveSteps(p *project.Project, steps []Step) error {
	rows := make([]Row, 0, len(steps))
	for _, s := range steps {
		rows = append(rows, Row{N: s.N, Title: s.Title, Detail: s.Detail, Out: s.Out,
			Image: s.Image, T: s.T, Kind: s.Kind, Click: s.Click, Control: s.Control})
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.Out("steps.json"), append(b, byte(10)), 0o644)
}

// Row is one step as it is written to steps.json: what the window shows, and
// enough of the action behind it that an edited list can be applied back to a
// rebuild without asking the person to record again.
type Row struct {
	N       int     `json:"n"`
	Title   string  `json:"title"`
	Detail  string  `json:"detail,omitempty"`
	Out     float64 `json:"out_ms"`
	Image   string  `json:"image"`
	T       int64   `json:"t"`
	Kind    string  `json:"kind"`
	Click   [2]int  `json:"click"`
	Control [4]int  `json:"control,omitempty"`
}

// LoadSteps reads the list a person may have edited.
// ValidEdits refuses a list that cannot be applied: no steps at all, or a step
// with no moment behind it. The engine's handler calls this before it writes
// anything, so a bad list never reaches the take's output.
func ValidEdits(rows []Row) error {
	if len(rows) == 0 {
		return errors.New("a take with no steps has nothing to show")
	}
	for i, r := range rows {
		if r.T <= 0 {
			return fmt.Errorf("step %d has no moment in the recording", i+1)
		}
		if strings.TrimSpace(r.Title) == "" {
			return fmt.Errorf("step %d has no name", i+1)
		}
	}
	return nil
}

func LoadSteps(p *project.Project) ([]Row, error) {
	b, err := os.ReadFile(p.Out("steps.json"))
	if err != nil {
		return nil, err
	}
	var rows []Row
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// ApplyEdits puts the person's list onto the steps the take produced: their
// words, their order, and nothing they deleted. The geometry stays the take's,
// because the frames happened once and cannot be reordered - only the way they
// are named and numbered can. A saved step that no longer matches an action is
// dropped rather than invented.
func ApplyEdits(derived []Step, saved []Row) []Step {
	byT := map[int64]Step{}
	for _, s := range derived {
		byT[s.T] = s
	}
	out := make([]Step, 0, len(saved))
	for i, row := range saved {
		st, ok := byT[row.T]
		if !ok {
			continue
		}
		if t := strings.TrimSpace(row.Title); t != "" {
			st.Title = t
		}
		// The detail is the person's too, including when they clear it: a step
		// they renamed should not keep the take's old description under it.
		st.Detail = strings.TrimSpace(row.Detail)
		st.N = i + 1
		out = append(out, st)
	}
	return out
}

// HTML writes the self-contained guide.
func HTML(p *project.Project, steps []Step, o Options, outPath string) error {
	o.defaults()
	dir := p.Out("guide")
	var b strings.Builder
	rtl := ""
	if o.RTL {
		rtl = ` dir="rtl"`
	}
	// A take with no start time has no date, and "1 January 1970" at the top of
	// a guide is a zero printed at a person. Nothing is better than that.
	when := ""
	if p.Take.Start > 0 {
		when = time.Unix(0, p.Take.Start*int64(time.Millisecond)).Local().Format("2 January 2006")
	}
	b.WriteString(`<!doctype html>
<html lang="en"` + rtl + `>
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + esc(o.Title) + `</title>
<script>try{if(new URLSearchParams(location.search).get('theme')==='dark'){document.documentElement.dataset.theme='dark';}}catch(e){}</script>
<style>
  :root{--ink:#0f172a;--muted:#64748b;--line:#e6ebf3;--accent:#4f46e5;--bg:#f7f8fb;--fig:#ffffff}
  /* Inside the app the guide follows the app: the window is dark, and a white
     document in a dark frame looks like two programs again. Opened on its own
     it stays a light document, which is what it is when it is shared. */
  :root[data-theme="dark"]{color-scheme:dark;--ink:#e8eefc;--muted:#8b9bb4;--line:#1f2937;
    --accent:#818cf8;--bg:#0b0f17;--fig:#0a0e16}
  *{box-sizing:border-box}
  body{margin:0;background:var(--bg);color:var(--ink);
    font-family:system-ui,-apple-system,"Segoe UI",Roboto,Arial,sans-serif;
    -webkit-font-smoothing:antialiased;line-height:1.5}
  .wrap{max-width:1000px;margin:0 auto;padding:56px 24px 96px}
  header{border-bottom:1px solid var(--line);padding-bottom:26px;margin-bottom:34px}
  .kicker{font-size:12.5px;font-weight:700;letter-spacing:.09em;text-transform:uppercase;color:var(--accent)}
  h1{margin:10px 0 10px;font-size:33px;letter-spacing:-.02em;font-weight:700;line-height:1.15}
  .meta{color:var(--muted);font-size:14px;display:flex;gap:18px;flex-wrap:wrap;align-items:center}
  .meta a{color:var(--accent);text-decoration:none;font-weight:600}
  ol{list-style:none;padding:0;margin:0;display:flex;flex-direction:column;gap:34px}
  li{display:flex;gap:20px}
  .num{flex:0 0 34px;height:34px;border-radius:50%;background:var(--accent);color:#fff;
    display:flex;align-items:center;justify-content:center;font-weight:700;font-size:15px;
    box-shadow:0 4px 12px rgba(79,70,229,.28)}
  .body{flex:1;min-width:0}
  h2{margin:3px 0 4px;font-size:18.5px;font-weight:650;letter-spacing:-.01em}
  .detail{color:var(--muted);font-size:14px;margin:0 0 14px}
  figure{margin:0;border:1px solid var(--line);border-radius:14px;overflow:hidden;background:var(--fig);
    box-shadow:0 1px 2px rgba(15,23,42,.05),0 10px 30px rgba(15,23,42,.05)}
  img{display:block;width:100%;height:auto}
  footer{margin-top:56px;color:var(--muted);font-size:13px;border-top:1px solid var(--line);padding-top:20px}
  :root[data-theme="dark"] figure{box-shadow:0 10px 30px rgba(0,0,0,.45)}
  @media print{body{background:#fff}.wrap{padding:0}figure{box-shadow:none}li{break-inside:avoid}}
</style>
</head>
<body><div class="wrap">
<header>
  <div class="kicker">` + esc(o.AppName) + `</div>
  <h1>` + esc(o.Title) + `</h1>
  <div class="meta"><span>` + strconv.Itoa(len(steps)) + ` steps</span>`)
	if when != "" {
		b.WriteString(`<span>` + when + `</span>`)
	}
	if clipExists(p) {
		b.WriteString(`<a href="clip.mp4">Watch the clip</a>`)
	}
	b.WriteString(`</div></header><ol>`)

	for _, s := range steps {
		data, err := os.ReadFile(filepath.Join(dir, s.Image))
		if err != nil {
			return err
		}
		enc := base64.StdEncoding.EncodeToString(data)
		b.WriteString(`<li><div class="num">` + strconv.Itoa(s.N) + `</div><div class="body">`)
		b.WriteString(`<h2>` + esc(s.Title) + `</h2>`)
		if s.Detail != "" {
			b.WriteString(`<p class="detail">` + esc(s.Detail) + `</p>`)
		}
		b.WriteString(`<figure><img alt="Step ` + strconv.Itoa(s.N) + `" src="data:image/png;base64,` + enc + `"></figure>`)
		b.WriteString(`</div></li>`)
	}
	b.WriteString(`</ol><footer>` + esc(o.AppName) + ` &middot; recorded once, written automatically</footer></div></body></html>`)
	return os.WriteFile(outPath, []byte(b.String()), 0o644)
}

// Markdown is the export a person pastes into the place their team already
// writes: a wiki, a repo, a ticket. The pictures sit beside it in guide/, so
// the links are relative and the whole folder can be moved in one piece; a
// base64 image inside Markdown is unreadable as text and unusable as a file.
func Markdown(p *project.Project, steps []Step, o Options, outPath string) error {
	o.defaults()
	when := ""
	if p.Take.Start > 0 {
		when = time.Unix(0, p.Take.Start*int64(time.Millisecond)).Local().Format("2 January 2006")
	}
	var b strings.Builder
	b.WriteString("# " + mdText(o.Title) + "\n\n")
	meta := strconv.Itoa(len(steps)) + " steps"
	if when != "" {
		meta += " · " + when
	}
	b.WriteString(meta + "\n\n")
	if clipExists(p) {
		b.WriteString("[Watch the clip](clip.mp4)\n\n")
	}
	for _, s := range steps {
		b.WriteString(strconv.Itoa(s.N) + ". **" + mdText(s.Title) + "**\n")
		if s.Detail != "" {
			b.WriteString("\n   " + mdText(s.Detail) + "\n")
		}
		b.WriteString("\n   ![Step " + strconv.Itoa(s.N) + "](" + mdURL("guide/"+s.Image) + ")\n\n")
	}
	b.WriteString("Recorded once with Onceover, and written automatically.\n")
	return os.WriteFile(outPath, []byte(b.String()), 0o644)
}

// mdText escapes what Markdown would otherwise read as markup, so a step called
// "Type *Acme*" is a name and not emphasis. Newlines inside a title become
// spaces: a list item is one line.
func mdText(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_",
		"[", "\\[", "]", "\\]", "<", "&lt;", ">", "&gt;", "\n", " ", "\r", " ")
	return r.Replace(s)
}

// mdURL keeps a link working when a path holds a space or a bracket, which a
// take name can.
func mdURL(s string) string {
	r := strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E")
	return r.Replace(s)
}

func clipExists(p *project.Project) bool {
	_, err := os.Stat(p.Out("clip.mp4"))
	return err == nil
}

func esc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
func dist(x, y float64) float64 { return math.Sqrt(x*x + y*y) }

// windowName is the application a step happened in, from the window title
// recorded with the click. It is used only when the control itself had no name.
func windowName(p *project.Project, a action) string {
	for _, e := range p.Events {
		if e.T == a.t && e.Title != "" {
			t := strings.TrimSpace(e.Title)
			if i := strings.LastIndex(t, " - "); i >= 0 {
				t = strings.TrimSpace(t[i+3:])
			}
			return t
		}
	}
	return ""
}
