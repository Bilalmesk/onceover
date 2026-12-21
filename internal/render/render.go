// Package render turns a capture plus a camera path into the clip: the screen
// sits in a rounded card on a dark field, the camera pushes in on the action,
// the pointer is drawn cleanly, clicks pulse, and idle time is already gone by
// the time we get here.
package render

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/redact"
	"github.com/Bilalmesk/onceover/internal/stepcut"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

// Options are the look of the clip.
type Options struct {
	Out        string
	W, H       int
	FPS        int
	Pad        int
	Radius     int
	CRF        int
	Preset     string
	BlurRadius int
	Fast       bool // cheap resampling, for tests
	// OnFrame, when set, is called as frames are written, so a caller can say
	// how far along a render is instead of showing a spinner.
	OnFrame func(done, total int)
	// OnStage names what the render is doing, including the teardown, because
	// "after the last frame" is a stage of its own and a hang there looks like
	// a hang anywhere.
	OnStage func(stage string)
	// Ctx, when set, stops the render between frames.
	Ctx context.Context
	// Shots, when set, is the video as steps: one held crop per action and the
	// whole window between them. It replaces the camera, because a step is what
	// a person follows and a camera that reframes constantly is tiring.
	Shots []stepcut.Shot
	// Away is every stretch, in source milliseconds, where the take's own
	// window was not the one in front. Those frames are covered rather than
	// cut: cutting would invalidate the clock the steps and the captions are
	// placed on, and a clip that jumps reads as a mistake. The person is told
	// how many frames were covered.
	Away [][2]int64
	// StepTotal is how many steps the run has, for the caption's counter.
	StepTotal int
}

// Defaults fills in a good look.
func (o *Options) defaults() {
	if o.W == 0 {
		o.W = 1600
	}
	if o.H == 0 {
		o.H = 900
	}
	if o.FPS == 0 {
		o.FPS = 24
	}
	if o.Pad == 0 {
		o.Pad = 30
	}
	if o.Radius == 0 {
		o.Radius = 18
	}
	if o.CRF == 0 {
		o.CRF = 19
	}
	if o.Preset == "" {
		o.Preset = "medium"
	}
	if o.BlurRadius == 0 {
		o.BlurRadius = 12
	}
}

// Stats describes what was produced.
type Stats struct {
	Frames    int
	Seconds   float64
	CutMs     float64
	SourceSec float64
	// Masked is how many frames were covered because another window was in
	// front at that moment.
	Masked int
}

type palette struct {
	bgTop, bgBottom color.RGBA
	glow            color.RGBA
}

var defaultPalette = palette{
	bgTop:    color.RGBA{10, 14, 21, 255},
	bgBottom: color.RGBA{19, 26, 39, 255},
	glow:     color.RGBA{74, 91, 209, 255},
}

// CardGeometry is where the capture sits in the finished clip. One function
// says it, so a check that has to look at the card can ask instead of working it
// out again in another language.
func CardGeometry(srcW, srcH, outW, outH, pad int) (x, y, w, h int) {
	if pad == 0 {
		pad = 30
	}
	h = outH - 2*pad
	if srcH <= 0 {
		return 0, pad, outW, h
	}
	w = int(math.Round(float64(h) * float64(srcW) / float64(srcH)))
	w &^= 1
	x = (outW - w) / 2
	return x, pad, w, h
}

// shotRect is where the frame looks for one step: the shot's own crop, held
// still, and eased back to the whole window over the last moments so the next
// step cuts in from a full frame rather than from a close-up.
func shotRect(sh stepcut.Shot, tSrc float64, vw, vh int) camera.Rect {
	r := camera.Rect{X: float64(sh.Rect[0]), Y: float64(sh.Rect[1]),
		W: float64(sh.Rect[2]), H: float64(sh.Rect[3])}
	if sh.Step == 0 {
		return camera.Rect{X: 0, Y: 0, W: float64(vw), H: float64(vh)}
	}
	const pull = 260.0
	left := float64(sh.To) - tSrc
	if left >= pull {
		return r
	}
	k := smoothstep((pull - left) / pull)
	whole := camera.Rect{X: 0, Y: 0, W: float64(vw), H: float64(vh)}
	return camera.Rect{
		X: r.X + (whole.X-r.X)*k,
		Y: r.Y + (whole.Y-r.Y)*k,
		W: r.W + (whole.W-r.W)*k,
		H: r.H + (whole.H-r.H)*k,
	}
}

// OpenWideMs is how long the clip shows the whole window before the camera
// starts working. The clip begins a beat before the first click, which is the
// middle of the push-in: without this the opening frames are a close-up and the
// rest of the clip is a different size, which reads as pieces spliced together
// rather than one shot that moves.
const OpenWideMs = 420

// openWide blends the camera toward the whole frame for the opening beat, so
// the first frame of a clip is always the window as a person knows it.
func openWide(r camera.Rect, tOut float64, vw, vh int) camera.Rect {
	if tOut >= OpenWideMs || vw <= 0 || vh <= 0 {
		return r
	}
	// Smoothstep, not ease: this one has to leave the wide shot gently, or the
	// opening frame is followed by a lurch.
	k := smoothstep(tOut / OpenWideMs)
	return camera.Rect{
		X: r.X * k,
		Y: r.Y * k,
		W: float64(vw) + (r.W-float64(vw))*k,
		H: float64(vh) + (r.H-float64(vh))*k,
	}
}

// Clip renders the project and writes an mp4.
func Clip(p *project.Project, cam *camera.Cam, tl *timeline.Map, spans []redact.Span, opt Options) (Stats, error) {
	opt.defaults()
	var st Stats
	vw, vh := p.Take.Width, p.Take.Height
	if vw == 0 || vh == 0 {
		return st, errors.New("take.json has no frame size")
	}
	srcFPS := p.Take.FPS
	if srcFPS == 0 {
		srcFPS = opt.FPS
	}

	// Card geometry: keep the source aspect ratio, pad the field.
	cx, cy, cardW, cardH := CardGeometry(vw, vh, opt.W, opt.H, opt.Pad)
	card := image.Rect(cx, cy, cx+cardW, cy+cardH)

	base := buildBackdrop(opt.W, opt.H, card, opt.Radius, defaultPalette)
	mask := roundMask(cardW, cardH, opt.Radius)

	// Encoder.
	enc := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-s", fmt.Sprintf("%dx%d", opt.W, opt.H),
		"-r", fmt.Sprint(opt.FPS), "-i", "-",
		"-an", "-c:v", "libx264", "-preset", opt.Preset, "-crf", fmt.Sprint(opt.CRF),
		"-pix_fmt", "yuv420p", "-movflags", "+faststart", opt.Out)
	encIn, err := enc.StdinPipe()
	if err != nil {
		return st, err
	}
	// ffmpeg's own words go to a file, never to a pipe Go has to drain. A pipe
	// read by a goroutine only ends at EOF, and EOF only comes when every
	// process holding the write end has gone: one child that inherits that
	// handle is enough to make Wait block on a copy that cannot finish.
	encErr, err := os.CreateTemp("", "onceover-enc-*.log")
	if err != nil {
		return st, err
	}
	defer func() { _ = os.Remove(encErr.Name()) }()
	enc.Stderr = encErr
	if err := enc.Start(); err != nil {
		return st, fmt.Errorf("start ffmpeg encoder: %w", err)
	}

	// Decoder.
	dec := exec.Command("ffmpeg", "-v", "error", "-i", p.Source(), "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	decOut, err := dec.StdoutPipe()
	if err != nil {
		return st, err
	}
	decErr, err := os.CreateTemp("", "onceover-dec-*.log")
	if err != nil {
		return st, err
	}
	defer func() { _ = os.Remove(decErr.Name()) }()
	dec.Stderr = decErr
	if err := dec.Start(); err != nil {
		return st, fmt.Errorf("start ffmpeg decoder: %w", err)
	}

	frameBytes := vw * vh * 3
	frameBuf := make([]byte, frameBytes)
	cur := image.NewRGBA(image.Rect(0, 0, vw, vh))
	// frameEnd is the end of the frame in hand, so it starts at zero: the loop
	// reads until the frame in hand covers tSrc. Starting it at one frame's
	// length made every read land one frame early, which is how the clip's
	// first frame was the last frame of the window before the take's.
	var frameEnd float64
	haveFrame := false

	w := bufio.NewWriterSize(encIn, 1<<20)
	rgb := make([]byte, opt.W*opt.H*3)
	canvas := image.NewRGBA(base.Bounds())
	track := BuildTrack(p.Events, tl.Duration)
	clicks := Clicks(p.Events)

	// One caption per step, drawn once: the step's place in the run and what it
	// says. A video watched at a third of its size has to stay readable, so the
	// type size comes from the card, not from the output.
	captions := map[int]*image.RGBA{}
	if len(opt.Shots) > 0 {
		for _, sh := range opt.Shots {
			if sh.Step == 0 {
				continue
			}
			if _, ok := captions[sh.Step]; ok {
				continue
			}
			captions[sh.Step] = captionImage(sh.Step, opt.StepTotal, sh.Title, cardW, cardH)
		}
	}

	totalFrames := int(math.Ceil(tl.Total / (1000 / float64(opt.FPS))))

	for i := 0; i < totalFrames; i++ {
		if opt.Ctx != nil {
			select {
			case <-opt.Ctx.Done():
				encIn.Close()
				_ = dec.Process.Kill()
				return st, opt.Ctx.Err()
			default:
			}
		}
		tOut := float64(i) * 1000 / float64(opt.FPS)
		tSrc := tl.Src(tOut)
		for frameEnd <= tSrc || !haveFrame {
			if _, err := io.ReadFull(decOut, frameBuf); err != nil {
				if err == io.EOF || err == io.ErrUnexpectedEOF {
					break
				}
				return st, err
			}
			// ffmpeg hands back packed rgb24; the compositor works in RGBA.
			for pi, qi := 0, 0; pi < len(frameBuf); pi, qi = pi+3, qi+4 {
				cur.Pix[qi] = frameBuf[pi]
				cur.Pix[qi+1] = frameBuf[pi+1]
				cur.Pix[qi+2] = frameBuf[pi+2]
				cur.Pix[qi+3] = 255
			}
			frameEnd += 1000 / float64(srcFPS)
			haveFrame = true
		}
		if !haveFrame {
			break
		}

		if len(spans) > 0 {
			redact.Blur(cur, spans, tSrc, opt.BlurRadius)
		}

		var rect camera.Rect
		var shot stepcut.Shot
		haveShot := false
		if len(opt.Shots) > 0 {
			shot, haveShot = stepcut.At(opt.Shots, int64(tSrc))
			if haveShot {
				rect = shotRect(shot, tSrc, vw, vh)
			} else {
				rect = camera.Rect{X: 0, Y: 0, W: float64(vw), H: float64(vh)}
			}
		} else {
			rect = openWide(cam.At(tSrc), tOut, vw, vh)
		}
		// The card is recomposited from every frame. There used to be a cache
		// here keyed on the camera's rectangle, and a rectangle is a crop of a
		// moving picture: "the crop did not move" is not "the image did not
		// change". While the camera was still the card kept the frame from the
		// last time it moved, which is how a clip opened on a console window
		// that had been gone for two seconds - and passed every check that
		// asked where the steps were, because the timeline was right all along.
		scaled := image.NewRGBA(image.Rect(0, 0, cardW, cardH))
		src := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(cur.Bounds())
		if src.Empty() {
			src = cur.Bounds()
		}
		var scaler xdraw.Interpolator = xdraw.CatmullRom
		if opt.Fast {
			scaler = xdraw.ApproxBiLinear
		}
		scaler.Scale(scaled, scaled.Bounds(), cur, src, draw.Src, nil)

		copy(canvas.Pix, base.Pix)
		away := false
		for _, sp := range opt.Away {
			if tSrc >= float64(sp[0]) && tSrc < float64(sp[1]) {
				away = true
				break
			}
		}
		if away {
			// Not the take's window, so not the take's picture. A flat surface
			// in the card's place, with the step's caption still on it, says
			// that something was covered without showing it.
			coverMasked(canvas, card.Min, cardW, cardH, mask, color.RGBA{28, 33, 45, 255})
			st.Masked++
		} else {
			blendMasked(canvas, card.Min, scaled, mask)
		}

		// Pointer.
		if px, py, vis := track.At(tSrc); vis && !away {
			cx := (px - rect.X) / rect.W * float64(cardW)
			cy := (py - rect.Y) / rect.H * float64(cardH)
			press := 1.0
			for _, c := range clicks {
				d := tSrc - float64(c.T)
				if d >= 0 && d < 130 {
					press = 1 - 0.12*(1-d/130)
				}
			}
			drawPointer(canvas, card.Min.X+int(cx), card.Min.Y+int(cy), 27*press)
			for _, c := range clicks {
				d := tSrc - float64(c.T)
				if d < -40 || d > 520 {
					continue
				}
				rcx := (float64(c.X) - rect.X) / rect.W * float64(cardW)
				rcy := (float64(c.Y) - rect.Y) / rect.H * float64(cardH)
				prog := math.Max(0, d) / 520
				drawPulse(canvas, card.Min.X+int(rcx), card.Min.Y+int(rcy), prog)
			}
		}

		// The step's caption, on the card, after the pointer so it is never
		// hidden by it.
		if haveShot && shot.Step > 0 {
			if cap := captions[shot.Step]; cap != nil {
				margin := int(float64(cardH) * 0.045)
				blendOver(canvas, image.Pt(card.Min.X+margin, card.Min.Y+cardH-margin-cap.Bounds().Dy()), cap)
			}
		}

		// The encoder takes packed rgb24; the canvas is RGBA.
		for pi, qi := 0, 0; pi < len(canvas.Pix); pi, qi = pi+4, qi+3 {
			rgb[qi] = canvas.Pix[pi]
			rgb[qi+1] = canvas.Pix[pi+1]
			rgb[qi+2] = canvas.Pix[pi+2]
		}
		if _, err := w.Write(rgb); err != nil {
			return st, err
		}
		st.Frames++
		if opt.OnFrame != nil && (st.Frames%10 == 0 || st.Frames == totalFrames) {
			opt.OnFrame(st.Frames, totalFrames)
		}
	}

	// The decoder is stopped first: it has nothing left to give, and holding it
	// open while waiting on the encoder is how a finished render hangs. Each
	// step of the teardown names itself, so a hang here can never again be
	// reported as a hang in the render.
	if opt.OnStage != nil {
		opt.OnStage("stopping the decoder")
	}
	_ = decOut.Close()
	_ = dec.Process.Kill()
	decDone := make(chan struct{}, 1)
	go func() { _ = dec.Wait(); decDone <- struct{}{} }()
	select {
	case <-decDone:
	case <-time.After(10 * time.Second):
		// It is already dead; waiting on it further would only be waiting on
		// bookkeeping. Let go of the handle instead of stalling the build.
		fmt.Fprintf(os.Stderr, "onceover: the decoder did not report back after being stopped; carrying on\n")
		_ = dec.Process.Release()
	}

	if opt.OnStage != nil {
		opt.OnStage("finishing the clip")
	}
	if err := w.Flush(); err != nil {
		return st, err
	}
	if err := encIn.Close(); err != nil {
		return st, err
	}

	// ffmpeg should exit as soon as its input closes. If it does not, say so
	// instead of waiting forever.
	done := make(chan error, 1)
	go func() { done <- enc.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return st, fmt.Errorf("encode: %w (%s)", err, readText(encErr))
		}
	case <-time.After(90 * time.Second):
		_ = enc.Process.Kill()
		<-done
		return st, fmt.Errorf("ffmpeg did not finish the clip within 90s of the last frame (%s)", readText(encErr))
	case <-ctxDone(opt.Ctx):
		_ = enc.Process.Kill()
		<-done
		return st, context.Canceled
	}
	st.Seconds = float64(st.Frames) / float64(opt.FPS)
	st.CutMs = tl.Cut
	st.SourceSec = tl.Duration / 1000
	if st.Frames == 0 {
		return st, errors.New("no frames rendered")
	}
	return st, nil
}

// readText returns what ffmpeg wrote to its log file, trimmed. The file is
// closed by the time this runs, so the contents are complete.
func readText(f *os.File) string {
	if f == nil {
		return ""
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ctxDone turns an optional context into a channel that never fires, so the
// select above reads the same whether or not the caller passed one.
func ctxDone(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	return ctx.Done()
}

// buildBackdrop paints the field: a dark gradient with a soft glow behind the
// card and a blurred shadow under it.
func buildBackdrop(w, h int, card image.Rectangle, radius int, pal palette) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h-1)
		c := lerpColor(pal.bgTop, pal.bgBottom, t)
		for x := 0; x < w; x++ {
			i := y*img.Stride + x*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
		}
	}
	// Glow behind the card.
	gx := float64(card.Dx()) * 0.55
	gy := float64(card.Dy()) * 0.75
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := (float64(x) - float64(w)/2) / gx
			dy := (float64(y) - float64(h)/2) / gy
			d := math.Sqrt(dx*dx + dy*dy)
			if d >= 1 {
				continue
			}
			a := math.Pow(1-d, 2.2) * 0.30
			i := y*img.Stride + x*4
			img.Pix[i] = uint8(float64(img.Pix[i])*(1-a) + float64(pal.glow.R)*a)
			img.Pix[i+1] = uint8(float64(img.Pix[i+1])*(1-a) + float64(pal.glow.G)*a)
			img.Pix[i+2] = uint8(float64(img.Pix[i+2])*(1-a) + float64(pal.glow.B)*a)
		}
	}
	// Shadow.
	sh := image.NewRGBA(image.Rect(0, 0, w, h))
	r := card.Add(image.Pt(-6, 6))
	fillRoundRect(sh, r, radius+6, color.RGBA{0, 0, 0, 255})
	redact.BoxBlur(sh, sh.Bounds(), 26)
	for i := 0; i < len(sh.Pix); i += 4 {
		a := float64(sh.Pix[i+3]) / 255 * 0.62
		if a <= 0 {
			continue
		}
		img.Pix[i] = uint8(float64(img.Pix[i]) * (1 - a))
		img.Pix[i+1] = uint8(float64(img.Pix[i+1]) * (1 - a))
		img.Pix[i+2] = uint8(float64(img.Pix[i+2]) * (1 - a))
	}
	return img
}

func roundMask(w, h, radius int) []uint8 {
	m := make([]uint8, w*h)
	rf := float64(radius)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var cov float64 = 1
			// Distance into the corner arcs.
			px, py := float64(x)+0.5, float64(y)+0.5
			cx := math.Min(math.Max(px, rf), float64(w)-rf)
			cy := math.Min(math.Max(py, rf), float64(h)-rf)
			if (px < rf || px > float64(w)-rf) && (py < rf || py > float64(h)-rf) {
				d := math.Hypot(px-cx, py-cy)
				cov = clamp01(rf - d + 0.5)
			}
			m[y*w+x] = uint8(cov * 255)
		}
	}
	return m
}

// coverMasked fills the card's rounded shape with one colour, so a frame that
// is not the take's window reads as covered rather than as a broken picture.
func coverMasked(dst *image.RGBA, at image.Point, w, h int, mask []uint8, c color.RGBA) {
	for y := 0; y < h; y++ {
		di := (at.Y+y)*dst.Stride + at.X*4
		for x := 0; x < w; x++ {
			a := int(mask[y*w+x])
			if a == 0 {
				continue
			}
			if a == 255 {
				dst.Pix[di] = c.R
				dst.Pix[di+1] = c.G
				dst.Pix[di+2] = c.B
				dst.Pix[di+3] = 255
			} else {
				ia := 255 - a
				dst.Pix[di] = uint8((int(c.R)*a + int(dst.Pix[di])*ia) / 255)
				dst.Pix[di+1] = uint8((int(c.G)*a + int(dst.Pix[di+1])*ia) / 255)
				dst.Pix[di+2] = uint8((int(c.B)*a + int(dst.Pix[di+2])*ia) / 255)
			}
			di += 4
		}
	}
}

func blendMasked(dst *image.RGBA, at image.Point, src *image.RGBA, mask []uint8) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	for y := 0; y < h; y++ {
		di := (at.Y+y)*dst.Stride + at.X*4
		si := y * src.Stride
		for x := 0; x < w; x++ {
			a := int(mask[y*w+x])
			if a == 0 {
				continue
			}
			if a == 255 {
				copy(dst.Pix[di:di+4], src.Pix[si:si+4])
			} else {
				ia := 255 - a
				for c := 0; c < 3; c++ {
					dst.Pix[di+c] = uint8((int(src.Pix[si+c])*a + int(dst.Pix[di+c])*ia) / 255)
				}
			}
			di += 4
			si += 4
		}
	}
}

func fillRoundRect(img *image.RGBA, r image.Rectangle, radius int, c color.RGBA) {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return
	}
	rf := float64(radius)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			px, py := float64(x-r.Min.X)+0.5, float64(y-r.Min.Y)+0.5
			w, h := float64(r.Dx()), float64(r.Dy())
			cx := math.Min(math.Max(px, rf), w-rf)
			cy := math.Min(math.Max(py, rf), h-rf)
			cov := 1.0
			if (px < rf || px > w-rf) && (py < rf || py > h-rf) {
				cov = clamp01(rf - math.Hypot(px-cx, py-cy) + 0.5)
			}
			if cov <= 0 {
				continue
			}
			i := y*img.Stride + x*4
			a := cov * float64(c.A) / 255
			img.Pix[i] = uint8(float64(img.Pix[i])*(1-a) + float64(c.R)*a)
			img.Pix[i+1] = uint8(float64(img.Pix[i+1])*(1-a) + float64(c.G)*a)
			img.Pix[i+2] = uint8(float64(img.Pix[i+2])*(1-a) + float64(c.B)*a)
			img.Pix[i+3] = 255
		}
	}
}

var pointerPoly = [][2]float64{
	{0, 0}, {0, 17.4}, {4.3, 13.5}, {7.0, 19.9}, {9.9, 18.6}, {7.2, 12.4}, {12.9, 12.4},
}

func drawPointer(img *image.RGBA, x, y int, height float64) {
	s := height / 19.9
	if s <= 0 {
		return
	}
	// Shadow.
	drawPoly(img, x+2, y+3, pointerPoly, s, color.RGBA{0, 0, 0, 90})
	// Dark body, then white body inset, which reads as an outline.
	drawPoly(img, x, y, pointerPoly, s, color.RGBA{17, 24, 39, 235})
	cx, cy := centroid(pointerPoly)
	inner := make([][2]float64, len(pointerPoly))
	for i, p := range pointerPoly {
		inner[i] = [2]float64{cx + (p[0]-cx)*0.78, cy + (p[1]-cy)*0.78}
	}
	drawPoly(img, x, y, inner, s, color.RGBA{255, 255, 255, 255})
}

func centroid(p [][2]float64) (float64, float64) {
	var sx, sy float64
	for _, q := range p {
		sx += q[0]
		sy += q[1]
	}
	return sx / float64(len(p)), sy / float64(len(p))
}

func drawPoly(img *image.RGBA, ox, oy int, poly [][2]float64, s float64, c color.RGBA) {
	if len(poly) < 3 {
		return
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range poly {
		minX = math.Min(minX, p[0])
		maxX = math.Max(maxX, p[0])
		minY = math.Min(minY, p[1])
		maxY = math.Max(maxY, p[1])
	}
	w := int(math.Ceil((maxX-minX)*s)) + 3
	h := int(math.Ceil((maxY-minY)*s)) + 3
	if w <= 0 || h <= 0 {
		return
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	var r vector.Rasterizer
	r.Reset(w, h)
	r.MoveTo(float32((poly[0][0]-minX)*s+1), float32((poly[0][1]-minY)*s+1))
	for _, p := range poly[1:] {
		r.LineTo(float32((p[0]-minX)*s+1), float32((p[1]-minY)*s+1))
	}
	r.ClosePath()
	r.Draw(mask, mask.Bounds(), image.NewUniform(color.Alpha{255}), image.Point{})
	blendAlpha(img, ox+int(minX*s)-1, oy+int(minY*s)-1, mask, c)
}

func blendAlpha(dst *image.RGBA, ox, oy int, m *image.Alpha, c color.RGBA) {
	b := dst.Bounds()
	for y := 0; y < m.Rect.Dy(); y++ {
		dy := oy + y
		if dy < b.Min.Y || dy >= b.Max.Y {
			continue
		}
		for x := 0; x < m.Rect.Dx(); x++ {
			dx := ox + x
			if dx < b.Min.X || dx >= b.Max.X {
				continue
			}
			a := int(m.Pix[y*m.Stride+x]) * int(c.A) / 255
			if a == 0 {
				continue
			}
			i := dy*dst.Stride + dx*4
			ia := 255 - a
			dst.Pix[i] = uint8((int(dst.Pix[i])*ia + int(c.R)*a) / 255)
			dst.Pix[i+1] = uint8((int(dst.Pix[i+1])*ia + int(c.G)*a) / 255)
			dst.Pix[i+2] = uint8((int(dst.Pix[i+2])*ia + int(c.B)*a) / 255)
			dst.Pix[i+3] = 255
		}
	}
}

func drawPulse(img *image.RGBA, cx, cy int, prog float64) {
	if prog < 0 || prog > 1 {
		return
	}
	radius := 10 + 30*ease(prog)
	width := 3.2 * (1 - prog*0.5)
	alpha := (1 - prog) * 200
	// Filled dot at the start.
	if prog < 0.18 {
		a := (1 - prog/0.18) * 190
		fillCircle(img, cx, cy, 7, color.RGBA{255, 255, 255, uint8(a)})
	}
	ring(img, cx, cy, radius, width, color.RGBA{255, 255, 255, uint8(alpha)})
}

func ring(img *image.RGBA, cx, cy int, radius, width float64, c color.RGBA) {
	r0 := radius - width/2
	r1 := radius + width/2
	x0, x1 := cx-int(r1)-2, cx+int(r1)+2
	y0, y1 := cy-int(r1)-2, cy+int(r1)+2
	b := img.Bounds()
	for y := y0; y <= y1; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := x0; x <= x1; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			d := math.Hypot(float64(x-cx), float64(y-cy))
			cov := clamp01(math.Min(d-r0, r1-d) + 0.5)
			if cov <= 0 {
				continue
			}
			a := cov * float64(c.A) / 255
			i := y*img.Stride + x*4
			img.Pix[i] = uint8(float64(img.Pix[i])*(1-a) + float64(c.R)*a)
			img.Pix[i+1] = uint8(float64(img.Pix[i+1])*(1-a) + float64(c.G)*a)
			img.Pix[i+2] = uint8(float64(img.Pix[i+2])*(1-a) + float64(c.B)*a)
		}
	}
}

func fillCircle(img *image.RGBA, cx, cy int, r float64, c color.RGBA) {
	b := img.Bounds()
	for y := cy - int(r) - 2; y <= cy+int(r)+2; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := cx - int(r) - 2; x <= cx+int(r)+2; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			d := math.Hypot(float64(x-cx), float64(y-cy))
			cov := clamp01(r - d + 0.5)
			if cov <= 0 {
				continue
			}
			a := cov * float64(c.A) / 255
			i := y*img.Stride + x*4
			img.Pix[i] = uint8(float64(img.Pix[i])*(1-a) + float64(c.R)*a)
			img.Pix[i+1] = uint8(float64(img.Pix[i+1])*(1-a) + float64(c.G)*a)
			img.Pix[i+2] = uint8(float64(img.Pix[i+2])*(1-a) + float64(c.B)*a)
		}
	}
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func ease(t float64) float64 { return 1 - math.Pow(1-t, 2.2) }

// smoothstep is 0 at 0, 1 at 1, and flat at both ends.
func smoothstep(t float64) float64 {
	t = clamp01(t)
	return t * t * (3 - 2*t)
}

// Frame renders one composited frame at a source timestamp, for tests and for
// the guide's screenshots.
func Frame(p *project.Project, cam *camera.Cam, tSrc float64, opt Options) (*image.RGBA, error) {
	opt.defaults()
	vw, vh := p.Take.Width, p.Take.Height
	cardH := opt.H - 2*opt.Pad
	cardW := int(math.Round(float64(cardH) * float64(vw) / float64(vh)))
	cardW &^= 1
	card := image.Rect((opt.W-cardW)/2, opt.Pad, (opt.W-cardW)/2+cardW, opt.Pad+cardH)
	base := buildBackdrop(opt.W, opt.H, card, opt.Radius, defaultPalette)
	mask := roundMask(cardW, cardH, opt.Radius)

	cur, err := ExtractFrame(p, tSrc)
	if err != nil {
		return nil, err
	}
	rect := cam.At(tSrc)
	scaled := image.NewRGBA(image.Rect(0, 0, cardW, cardH))
	src := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(cur.Bounds())
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), cur, src, draw.Src, nil)
	blendMasked(base, card.Min, scaled, mask)
	return base, nil
}

// ExtractFrame decodes one frame of the source at a timestamp.
func ExtractFrame(p *project.Project, tSrc float64) (*image.RGBA, error) {
	vw, vh := p.Take.Width, p.Take.Height
	out := make([]byte, vw*vh*3)
	cmd := exec.Command("ffmpeg", "-v", "error", "-ss", fmt.Sprintf("%.3f", tSrc/1000),
		"-i", p.Source(), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	logFile, err := os.CreateTemp("", "onceover-frame-*.log")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(logFile.Name()) }()
	cmd.Stderr = logFile
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_, rerr := io.ReadFull(stdout, out)
	_ = stdout.Close()
	// The same rule as the clip: one process, one frame, and never an
	// unbounded wait on something that has already done its work.
	waited := make(chan struct{}, 1)
	go func() { _ = cmd.Wait(); waited <- struct{}{} }()
	select {
	case <-waited:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		<-waited
	}
	if rerr != nil {
		return nil, fmt.Errorf("decode frame at %.0fms: %w (%s)", tSrc, rerr, readText(logFile))
	}
	img := image.NewRGBA(image.Rect(0, 0, vw, vh))
	for i := 0; i < vw*vh; i++ {
		img.Pix[i*4] = out[i*3]
		img.Pix[i*4+1] = out[i*3+1]
		img.Pix[i*4+2] = out[i*3+2]
		img.Pix[i*4+3] = 255
	}
	return img, nil
}

// SavePNG writes an image.
func SavePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
