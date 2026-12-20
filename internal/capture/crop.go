package capture

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Bilalmesk/onceover/internal/model"
)

// CropOptions say what part of a finished capture is the task.
//
// A take is captured from the whole desktop, because the window a person works
// in is not known until they start working in it. Once the take is over, it is:
// the window the task happened in is the picture the guide and the clip should
// be made of, and everything else - the wallpaper, the taskbar, this app's own
// window - is not part of the task and does not belong in the artifact.
type CropOptions struct {
	// Region is the rectangle to keep, in the capture's own pixels. Zero keeps
	// everything.
	Region [4]int
}

// CropTake cuts a finished take down to the region the task happened in: the
// frames are re-cut, the frame size in take.json follows, and every event moves
// into the new origin. Events that fall outside are dropped, because a click
// that is not in the picture is not a step in the picture.
//
// The events are passed in rather than read back off disk: the recorder still
// holds them when it asks for this, and a function that reads a file the caller
// was supposed to have written is a function that fails on a missing write
// instead of doing its job.
//
// It returns the region actually applied, which is the requested one clamped to
// the capture and made even for the encoder.
func CropTake(dir string, o CropOptions, evs []model.Event) ([4]int, error) {
	var none [4]int
	take, err := readTake(dir)
	if err != nil {
		return none, err
	}
	region, keep := clampRegion(o.Region, take.Width, take.Height)

	evs = shiftEvents(evs, region, keep)

	// The events are written here whatever else happens, because this is where
	// they are put on disk: a take whose events are missing is a take the build
	// cannot start.
	if !keep {
		if err := model.SaveEvents(filepath.Join(dir, "events.jsonl"), evs); err != nil {
			return none, err
		}
		return none, nil
	}

	src := filepath.Join(dir, "source.mp4")
	tmp := filepath.Join(dir, "source-crop.mp4")
	ff, err := ffmpegTool()
	if err != nil {
		return none, err
	}
	cmd := exec.Command(ff, "-y", "-v", "error",
		"-i", src,
		"-vf", fmt.Sprintf("crop=%d:%d:%d:%d", region[2], region[3], region[0], region[1]),
		"-an", "-c:v", "libx264", "-preset", "veryfast", "-crf", "14",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart", tmp)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(tmp)
		return none, fmt.Errorf("crop %v: %w: %s", region, err, lastLine(out))
	}
	// The cut file replaces the capture only once it is whole, so a failed crop
	// leaves a take that can still be built.
	if err := os.Rename(tmp, src); err != nil {
		_ = os.Remove(tmp)
		return none, err
	}

	take.Width, take.Height = region[2], region[3]
	take.Crop = []int{region[0], region[1], region[2], region[3]}
	if err := writeTake(dir, take); err != nil {
		return none, err
	}
	if err := model.SaveEvents(filepath.Join(dir, "events.jsonl"), evs); err != nil {
		return none, err
	}
	return region, nil
}

func readTake(dir string) (*model.Take, error) {
	b, err := os.ReadFile(filepath.Join(dir, "take.json"))
	if err != nil {
		return nil, err
	}
	var t model.Take
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	if t.Width <= 0 || t.Height <= 0 {
		return nil, errors.New("take.json has no frame size")
	}
	return &t, nil
}

// clampRegion trims a requested region to the capture and makes it even, which
// the 4:2:0 encoder requires. A region that is not a real part of the picture -
// empty, or a sliver - is refused rather than turned into a one-pixel clip.
func clampRegion(r [4]int, w, h int) ([4]int, bool) {
	var none [4]int
	if r[2] <= 0 || r[3] <= 0 {
		return none, false
	}
	// The cut goes inside the rectangle it was given, never outside it. Rounding
	// the origin down to an even pixel - which is what this did - moved the left
	// and top edges one pixel out of the window, and a column of whatever was
	// behind the window came with it: two saturated pixels down the edge of the
	// step pictures, which at their size reads as a window that does not sit
	// flush. A take is the window and nothing else, so the origin rounds up and
	// the far edge rounds down. At most one pixel of the window is lost, and
	// none of the desktop is kept.
	x0, y0 := r[0], r[1]
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	x1, y1 := r[0]+r[2], r[1]+r[3]
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	x, y := (x0+1)&^1, (y0+1)&^1
	x1, y1 = x1&^1, y1&^1
	if x1 <= x || y1 <= y {
		return none, false
	}
	cw, ch := x1-x, y1-y
	// A window is at least a few hundred pixels; anything under this is a
	// mis-read rectangle, and cutting the take to it would ruin it.
	if cw < 160 || ch < 120 {
		return none, false
	}
	if cw >= w-2 && ch >= h-2 {
		return none, false // already the whole picture
	}
	return [4]int{x, y, cw, ch}, true
}

// shiftEvents moves events into the region's own coordinates and drops the ones
// that are not in the picture.
func shiftEvents(evs []model.Event, region [4]int, keep bool) []model.Event {
	ox, oy := 0, 0
	w, h := 0, 0
	if keep {
		ox, oy, w, h = region[0], region[1], region[2], region[3]
	}
	out := make([]model.Event, 0, len(evs))
	for _, e := range evs {
		// A click in the app's own window is the operator stopping the
		// recording, not part of the task.
		if e.Drop {
			continue
		}
		switch e.Type {
		case "click", "move", "scroll", "drag":
			x, y := e.X-ox, e.Y-oy
			if keep && (x < 0 || y < 0 || x >= w || y >= h) {
				continue
			}
			e.X, e.Y = x, y
		case "type", "key":
			// What was typed is part of the task wherever the pointer happened
			// to be, so it is kept and pulled inside the picture rather than
			// dropped: a step that loses its text is worse than one that is a
			// few pixels off.
			x, y := e.X-ox, e.Y-oy
			if keep {
				x = clampInt(x, 0, w-1)
				y = clampInt(y, 0, h-1)
			}
			e.X, e.Y = x, y
		}
		if len(e.Rect) == 4 && (ox != 0 || oy != 0) {
			e.Rect = []int{e.Rect[0] - ox, e.Rect[1] - oy, e.Rect[2], e.Rect[3]}
		}
		if len(e.Field) == 4 && (ox != 0 || oy != 0) {
			e.Field = []int{e.Field[0] - ox, e.Field[1] - oy, e.Field[2], e.Field[3]}
		}
		out = append(out, e)
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// contentsOf lists a directory, so a message about it names what is actually
// there instead of only what is not.
func contentsOf(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	if len(ents) == 0 {
		return "empty"
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return "it has " + strings.Join(names, ", ")
}

// ffmpegTool finds the ffmpeg a build would use: beside the executable first,
// so a shipped copy is always preferred over whatever happens to be installed.
func ffmpegTool() (string, error) {
	if exe, err := os.Executable(); err == nil {
		for _, name := range []string{"ffmpeg.exe", "ffmpeg"} {
			p := filepath.Join(filepath.Dir(exe), name)
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	for _, name := range []string{"ffmpeg", "ffmpeg.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("ffmpeg not found: put ffmpeg.exe next to onceover.exe or on PATH")
}

func lastLine(b []byte) string {
	s := string(b)
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	if i := len(s) - 1; i >= 0 {
		for j := i; j >= 0; j-- {
			if s[j] == '\n' {
				return s[j+1:]
			}
		}
	}
	return s
}

// LeftEdgePercent reports, for one row after another, how often the column at
// the left edge of a region is the same colour as the column just outside it.
//
// A window's own border does not continue the desktop behind it, so a low
// number means the region starts on the window. A high number means the region
// starts on whatever is behind the window - the wallpaper, the taskbar, a
// console - and the take is carrying a strip of somebody's screen. That is the
// defect this measures: four columns of wallpaper at the edge of a clip that
// every screenshot of it hides, because the guide crops to the control and
// never shows the frame.
// LeftEdge tells two things about the left edge of a region: how often its
// first column matches the column just outside it, and how many distinct
// colours that column has.
//
// The first number alone is a coin toss at a window with rounded corners or a
// translucent edge - half the rows agree with the desktop and half do not. The
// second is the one that decides: a window's border is one colour down its
// height, and wallpaper is not.
func LeftEdge(dir string, region [4]int, frameWidth int) (percent, distinct, away int, err error) {
	if region[0] < 2 || region[2] < 1 || region[3] < 1 {
		return 0, 0, 0, fmt.Errorf("no column outside %v to compare with", region)
	}
	ff, err := ffmpegTool()
	if err != nil {
		return 0, 0, 0, err
	}
	// A yuv420p source cannot be cropped at an odd column - the chroma is
	// halved - so the strip starts at an even column and the two columns that
	// matter are picked out by index instead: the one just outside the region,
	// and the region's own first column.
	outside := region[0] - 1
	x0 := outside
	if x0%2 != 0 {
		x0--
	}
	idx := outside - x0
	// The same constraint on the other axis: an odd height or an odd origin is
	// rounded by the filter, and a strip one row shorter than the count below
	// then reads as a broken measurement instead of a crop that moved. Both are
	// made even here, and the row count follows what was actually asked for.
	y0 := region[1]
	if y0%2 != 0 {
		y0--
	}
	rows := region[3] &^ 1
	if rows < 1 {
		return 0, 0, 0, fmt.Errorf("no rows in %v to compare", region)
	}
	cmd := exec.Command(ff, "-v", "error", "-i", filepath.Join(dir, "source.mp4"),
		"-frames:v", "1",
		"-vf", fmt.Sprintf("crop=4:%d:%d:%d", rows, x0, y0),
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("read the frame's edge: %w", err)
	}
	const row = 4 * 3
	if len(out) < row*rows {
		return 0, 0, 0, fmt.Errorf("the edge strip is %d bytes, wanted %d", len(out), row*rows)
	}
	same := 0
	seen := map[uint32]bool{}
	for y := 0; y < rows; y++ {
		a := out[y*row+idx*3 : y*row+idx*3+3]
		b := out[y*row+(idx+1)*3 : y*row+(idx+1)*3+3]
		if a[0] == b[0] && a[1] == b[1] && a[2] == b[2] {
			same++
		}
		// The edge column is the one inside the region; the one outside it is
		// the desktop and its colour count says nothing about the take.
		seen[uint32(b[0])<<16|uint32(b[1])<<8|uint32(b[2])] = true
	}
	// And the same column against a column of desktop well away from the
	// window, on the far side of it: if the edge is the desktop, it looks like
	// the desktop is looking elsewhere on the same frame.
	awayPct := 0
	awayX := region[0] + region[2] + 10
	if awayX >= frameWidth {
		awayX = region[0] - 10
	}
	if awayX >= 0 && awayX < frameWidth && awayX != region[0] {
		if strip, err := readColumn(ff, dir, awayX, y0, rows); err == nil {
			matches := 0
			for y := 0; y < rows; y++ {
				a := out[y*row+idx*3 : y*row+idx*3+3]
				b := strip[y*3 : y*3+3]
				if a[0] == b[0] && a[1] == b[1] && a[2] == b[2] {
					matches++
				}
			}
			awayPct = matches * 100 / rows
		}
	}
	return same * 100 / rows, len(seen), awayPct, nil
}

// readColumn is one column of one frame as rgb24, for comparing two places on
// the same picture.
func readColumn(ff, dir string, x, y, rows int) ([]byte, error) {
	x0 := x
	if x0%2 != 0 {
		x0--
	}
	cmd := exec.Command(ff, "-v", "error", "-i", filepath.Join(dir, "source.mp4"),
		"-frames:v", "1",
		"-vf", fmt.Sprintf("crop=2:%d:%d:%d", rows, x0, y),
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	if len(out) < rows*6 {
		return nil, fmt.Errorf("the column is %d bytes, wanted %d", len(out), rows*6)
	}
	col := make([]byte, rows*3)
	off := 0
	if x != x0 {
		off = 3
	}
	for y := 0; y < rows; y++ {
		copy(col[y*3:y*3+3], out[y*6+off:y*6+off+3])
	}
	return col, nil
}
