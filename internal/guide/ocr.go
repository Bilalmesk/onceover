package guide

import (
	"image"

	xdraw "golang.org/x/image/draw"
	"image/png"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Label is what OCR found at a point.
type Label struct {
	Text  string
	Above string
	Box   image.Rectangle
}

type tsvWord struct {
	block, par, line, word int
	box                    image.Rectangle
	conf                   float64
	text                   string
}

// readLabel reads the control under the point. UI text is 13 or 14 pixels
// tall, which tesseract cannot read reliably, so the region around the point
// is cut out and blown up three times first. It runs twice, once as captured
// and once inverted, because a button with white text on a colour is invisible
// to OCR the normal way round and dark text on white is invisible the other
// way.
func readLabel(img *image.RGBA, at image.Point) Label {
	const zoom = 3
	r := image.Rect(at.X-340, at.Y-200, at.X+340, at.Y+120).Intersect(img.Bounds())
	if r.Empty() {
		return Label{}
	}
	region := upscale(cropRGBA(img, r), zoom)
	var all []tsvWord
	// Sparse-text mode misses white-on-colour buttons that the default layout
	// analysis finds, and the reverse happens on dense rows, so ask for both.
	inv := invert(region)
	off := 0
	for _, v := range []*image.RGBA{region, inv} {
		for _, psm := range []string{"3", "11"} {
			all = append(all, ocrWords(v, psm, off)...)
			off += 100000
		}
	}
	for i := range all {
		all[i].box = image.Rect(
			r.Min.X+all[i].box.Min.X/zoom, r.Min.Y+all[i].box.Min.Y/zoom,
			r.Min.X+all[i].box.Max.X/zoom, r.Min.Y+all[i].box.Max.Y/zoom)
	}
	if len(all) == 0 {
		return Label{}
	}
	best := pickLine(all, at, 0)
	if best.Text == "" {
		return Label{}
	}
	above := pickAbove(all, at)
	best.Above = above
	return best
}

func ocrWords(img *image.RGBA, psm string, blockOffset int) []tsvWord {
	tmp, err := os.CreateTemp("", "onceover-ocr-*.png")
	if err != nil {
		return nil
	}
	path := tmp.Name()
	defer os.Remove(path)
	if err := png.Encode(tmp, img); err != nil {
		tmp.Close()
		return nil
	}
	tmp.Close()
	out, err := exec.Command("tesseract", path, "stdout", "--psm", psm, "tsv").Output()
	if err != nil {
		return nil
	}
	return parseTSV(string(out), blockOffset)
}

func upscale(src *image.RGBA, n int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, src.Rect.Dx()*n, src.Rect.Dy()*n))
	// A smooth filter matters: blocky nearest-neighbour upscaling makes the
	// antialiased edge of UI text look like noise to tesseract.
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func invert(img *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(img.Bounds())
	for i := 0; i < len(img.Pix); i += 4 {
		dst.Pix[i] = 255 - img.Pix[i]
		dst.Pix[i+1] = 255 - img.Pix[i+1]
		dst.Pix[i+2] = 255 - img.Pix[i+2]
		dst.Pix[i+3] = 255
	}
	return dst
}

// pickLine chooses the text under the point: the nearest line, narrowed to the
// words around the point when the line spans a whole row of the screen.
func pickLine(words []tsvWord, at image.Point, maxDist int) Label {
	if maxDist == 0 {
		maxDist = 70
	}
	type cand struct {
		text string
		box  image.Rectangle
		d    int
		conf float64
	}
	var cands []cand
	seen := map[[3]int]bool{}
	for _, w := range words {
		if w.conf < 35 || strings.TrimSpace(w.text) == "" || !hasLetter(w.text) {
			continue
		}
		k := [3]int{w.block, w.par, w.line}
		if seen[k] {
			continue
		}
		seen[k] = true
		// Collect the words on this line, then narrow to the ones near the
		// point so a wide row does not become the label.
		var near []tsvWord
		box := image.Rectangle{}
		var conf float64
		n := 0
		for _, o := range words {
			if o.block != w.block || o.par != w.par || o.line != w.line || o.conf < 35 {
				continue
			}
			box = box.Union(o.box)
			if rectDist(o.box, at) < 72 {
				near = append(near, o)
			}
			conf += o.conf
			n++
		}
		if n > 0 {
			conf /= float64(n)
		}
		use := near
		if len(use) == 0 {
			use = []tsvWord{w}
		}
		sort.SliceStable(use, func(i, j int) bool { return use[i].box.Min.X < use[j].box.Min.X })
		var parts []string
		nbox := image.Rectangle{}
		for _, o := range use {
			t := strings.Trim(strings.TrimSpace(o.text), "|_=~.,:;'`*()[]{}<>@#/\\")
			if !hasContent(t) && t != "&" && t != "+" && t != "-" {
				continue
			}
			parts = append(parts, t)
			nbox = nbox.Union(o.box)
		}
		if len(parts) == 0 {
			continue
		}
		text := strings.Join(parts, " ")
		d := 0
		if !at.In(box) {
			d = rectDist(box, at)
		}
		cands = append(cands, cand{text: text, box: nbox, d: d, conf: conf})
	}
	if len(cands) == 0 {
		return Label{}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].d != cands[j].d {
			return cands[i].d < cands[j].d
		}
		return cands[i].conf > cands[j].conf
	})
	// A neighbouring row can be just as close as the control itself; the
	// control's own label is the shorter one.
	c := cands[0]
	for _, o := range cands {
		if o.d > c.d+25 {
			break
		}
		if len(strings.Fields(o.text)) < len(strings.Fields(c.text)) {
			c = o
		}
	}
	if c.d > maxDist || len(c.text) > 60 {
		return Label{}
	}
	return Label{Text: strings.TrimSpace(c.text), Box: c.box}
}

// pickAbove finds the field label sitting just above a point.
func pickAbove(words []tsvWord, at image.Point) string {
	bestD, best := 1<<30, ""
	for _, w := range words {
		if w.conf < 45 || !hasLetter(w.text) {
			continue
		}
		if w.box.Max.Y <= at.Y-6 && at.Y-w.box.Max.Y <= 56 &&
			w.box.Min.X-40 < at.X && at.X < w.box.Max.X+260 &&
			len(w.text) <= 22 {
			if d := at.Y - w.box.Max.Y; d < bestD {
				bestD, best = d, strings.TrimSpace(w.text)
			}
		}
	}
	return best
}

func parseTSV(s string, blockOffset int) []tsvWord {
	var out []tsvWord
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if i == 0 || strings.TrimSpace(ln) == "" {
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) < 12 {
			continue
		}
		atoi := func(v string) int { n, _ := strconv.Atoi(v); return n }
		conf, _ := strconv.ParseFloat(f[10], 64)
		w := atoi(f[8])
		h := atoi(f[9])
		if w <= 0 || h <= 0 {
			continue
		}
		out = append(out, tsvWord{
			block: atoi(f[1]) + blockOffset, par: atoi(f[2]), line: atoi(f[3]), word: atoi(f[4]),
			box:  image.Rect(atoi(f[6]), atoi(f[7]), atoi(f[6])+w, atoi(f[7])+h),
			conf: conf, text: f[11],
		})
	}
	return out
}

// hasContent rejects the shapes tesseract makes out of a toggle switch or a
// stray border.
func hasContent(s string) bool {
	n := 0
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r > 127 {
			n++
		}
	}
	return n >= 2
}

func hasLetter(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r > 127 {
			return true
		}
	}
	return false
}

func rectDist(r image.Rectangle, p image.Point) int {
	dx := maxInt(maxInt(r.Min.X-p.X, p.X-r.Max.X), 0)
	dy := maxInt(maxInt(r.Min.Y-p.Y, p.Y-r.Max.Y), 0)
	return dx + dy
}

// readFieldText reads the value inside a field. It is the fallback for a
// session where the keyboard could not tell us what was typed: the field's own
// pixels always can, and they are what the reader is being shown anyway.
func readFieldText(shot *image.RGBA, field image.Rectangle) string {
	field = field.Intersect(shot.Bounds())
	if field.Empty() || field.Dx() < 40 {
		return ""
	}
	// A little padding so the caret and the field's edges are not the only
	// thing in the crop.
	r := field.Inset(-6).Intersect(shot.Bounds())
	region := upscale(cropRGBA(shot, r), 3)
	for _, v := range []*image.RGBA{region, invert(region)} {
		words := ocrWords(v, "7", 0)
		var parts []string
		for _, w := range words {
			t := strings.TrimSpace(w.text)
			if w.conf < 40 || !hasContent(t) {
				continue
			}
			parts = append(parts, t)
		}
		if len(parts) > 0 {
			out := strings.Join(parts, " ")
			// The caret is a vertical bar at the end of the value, not part of
			// what was typed.
			out = strings.TrimRight(out, "|_ ")
			if len(out) > 80 {
				out = out[:80]
			}
			return out
		}
	}
	return ""
}
