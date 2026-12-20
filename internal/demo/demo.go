// Package demo turns the same steps into a clickable walkthrough: one screen,
// one pulsing hotspot, click it and the next step appears. If the clip was
// rendered, the walkthrough can also play the matching moment of it.
package demo

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/project"
)

type stepJS struct {
	Title string  `json:"title"`
	Det   string  `json:"detail"`
	Img   string  `json:"img"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	T     float64 `json:"t"`
}

// HTML writes the interactive walkthrough.
// embedBudget is how much clip goes inside the page. A variable rather than a
// constant so the test that covers the oversized path can lower it instead of
// writing twenty megabytes to disk.
var embedBudget int64 = 20 << 20

// HTML writes the walkthrough. The bool says whether the clip travels inside
// the file or beside it, so the build can tell the person which they have.
func HTML(p *project.Project, steps []guide.Step, o guide.Options, outPath string) (bool, error) {
	dir := p.Out("guide")
	var data []stepJS
	for _, s := range steps {
		// The picture without the outline: the walkthrough's own dim and pulse
		// are the highlight, and a second box around the same control reads as
		// two selections instead of one.
		img := s.Plain
		if img == "" {
			img = s.Image // a take built before the plain picture existed
		}
		b, err := os.ReadFile(filepath.Join(dir, img))
		if err != nil {
			return false, err
		}
		data = append(data, stepJS{
			Title: s.Title, Det: s.Detail,
			Img: "data:image/png;base64," + base64.StdEncoding.EncodeToString(b),
			X:   s.Hot[0], Y: s.Hot[1], W: s.Hot[2], H: s.Hot[3], T: s.Out,
		})
	}
	title := o.Title
	if title == "" {
		title = "Walkthrough"
	}
	// The walkthrough is a single file a person can send. The pictures are
	// already inside it; the clip was the one thing left behind as a sibling,
	// which meant the file arrived and the playback did not.
	//
	// How big can that file be? Measured, on a 14.3s clip padded to size and
	// opened in Chrome: a 2 MB clip was ready at 165 ms, 20 MB at 477 ms, 48 MB
	// at 1029 ms, all of them playing. The browser is not what breaks. What
	// breaks is the file getting to the other person - Gmail's own help page
	// puts a personal account's attachment limit at 25 MB, and a mail client
	// counts the encoded bytes, which are a third larger than the clip. So the
	// budget is 20 MB of clip, about 27 MB of page.
	//
	// Over the budget the clip stays a sibling, and the page says so where the
	// person can read it: a sender who believes they are sending one file and
	// is not has found out too late, which is the failure this was meant to fix.
	clip, separate := "", false
	if b, err := os.ReadFile(p.Out("clip.mp4")); err == nil {
		if int64(len(b)) <= embedBudget {
			clip = "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(b)
		} else {
			clip, separate = "clip.mp4", true
		}
	}

	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + esc(title) + `</title>
<style>
  :root{--ink:#0f172a;--muted:#64748b;--accent:#4f46e5;--line:#e6ebf3}
  *{box-sizing:border-box}
  html,body{margin:0;height:100%}
  body{background:#0b0f17;color:#e8eefc;font-family:system-ui,-apple-system,"Segoe UI",Roboto,Arial,sans-serif;
    display:flex;flex-direction:column;align-items:center;justify-content:center;gap:18px;padding:28px}
  .stage{position:relative;width:min(1100px,92vw);border-radius:16px;overflow:hidden;
    box-shadow:0 30px 80px rgba(0,0,0,.55);background:#111827}
  .stage img{display:block;width:100%;height:auto}
  .hot{position:absolute;border-radius:10px;cursor:pointer;
    box-shadow:0 0 0 9999px rgba(6,10,18,.58);transition:box-shadow .2s}
  .hot:hover{box-shadow:0 0 0 9999px rgba(6,10,18,.42)}
  .hot::after{content:"";position:absolute;inset:-6px;border-radius:14px;
    animation:pulse 1.9s infinite;border:2px solid rgba(129,140,248,.55)}
  @keyframes pulse{0%{transform:scale(1);opacity:.9}70%{transform:scale(1.06);opacity:0}100%{opacity:0}}
  .bar{width:min(1100px,92vw);display:flex;align-items:center;gap:16px}
  .num{flex:0 0 auto;font-variant-numeric:tabular-nums;color:#94a3b8;font-size:13px;letter-spacing:.08em;text-transform:uppercase}
  .cap{flex:1;min-width:0}
  .cap h1{margin:0;font-size:19px;font-weight:650;letter-spacing:-.01em;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .cap p{margin:2px 0 0;color:#94a3b8;font-size:13.5px}
  .btn{border:1px solid #263243;background:#131a26;color:#e8eefc;border-radius:9px;height:36px;padding:0 14px;
    font-size:13.5px;font-weight:600;cursor:pointer;font-family:inherit}
  .btn:hover{background:#1a2331}
  .btn[disabled]{opacity:.4;cursor:default}
  .prog{width:min(1100px,92vw);height:3px;background:#1b2432;border-radius:2px;overflow:hidden}
  .prog i{display:block;height:100%;background:linear-gradient(90deg,#6366f1,#a5b4fc);width:0;transition:width .25s}
  .video{position:absolute;inset:0;display:none}
  .video video{width:100%;height:100%;display:block}
  .note{width:min(1100px,92vw);margin:0;color:#f0b46a;font-size:13px;line-height:1.45}
  .note[hidden]{display:none}
</style>
</head>
<body>
<div class="stage" id="stage">
  <img id="shot" alt="">
  <div class="hot" id="hot"></div>
  <div class="video" id="vidwrap"><video id="vid" playsinline></video></div>
</div>
<div class="bar">
  <div class="num" id="num">Step 1</div>
  <div class="cap"><h1 id="title"></h1><p id="detail"></p></div>
  <button class="btn" id="prev">Back</button>
  <button class="btn" id="play">Play this step</button>
  <button class="btn" id="next">Next</button>
</div>
<div class="prog"><i id="prog"></i></div>
<p class="note" id="clipnote" hidden></p>
<script>
const STEPS = `)
	b.WriteString(jsonSteps(data))
	b.WriteString(`;
const CLIP = ` + strconv.Quote(clip) + `;
const CLIP_SEPARATE = ` + strconv.FormatBool(separate) + `;
const NOTE = ` + strconv.Quote("The video travels beside this page as clip.mp4. It is too big to travel inside the page, so send both files together.") + `;
let i = 0;
const $ = id => document.getElementById(id);
if (CLIP_SEPARATE) { const n = $('clipnote'); n.textContent = NOTE; n.hidden = false; }
function render(){
  const s = STEPS[i];
  $('shot').src = s.img;
  $('title').textContent = s.title;
  $('detail').textContent = s.detail || '';
  $('num').textContent = 'Step ' + (i+1) + ' of ' + STEPS.length;
  const hot = $('hot');
  hot.style.left = (s.x*100) + '%';
  hot.style.top = (s.y*100) + '%';
  hot.style.width = (s.w*100) + '%';
  hot.style.height = (s.h*100) + '%';
  hot.style.display = 'block';
  $('prog').style.width = ((i+1)/STEPS.length*100) + '%';
  $('prev').disabled = i === 0;
  $('next').disabled = i === STEPS.length-1;
  $('play').disabled = !CLIP || s.t < 0;
  $('vidwrap').style.display = 'none';
}
function stop(){ const v=$('vid'); v.pause(); $('vidwrap').style.display='none'; $('hot').style.display='block'; }
$('hot').onclick = () => { if (i < STEPS.length-1) { i++; render(); } };
$('next').onclick = () => { if (i < STEPS.length-1) { i++; render(); } };
$('prev').onclick = () => { if (i > 0) { i--; render(); } };
$('play').onclick = () => {
  if (!CLIP) return;
  const s = STEPS[i], v = $('vid');
  $('vidwrap').style.display = 'block';
  $('hot').style.display = 'none';
  if (v.getAttribute('src') !== CLIP) v.setAttribute('src', CLIP);
  v.currentTime = Math.max(0, s.t/1000);
  const end = (i+1 < STEPS.length ? STEPS[i+1].t/1000 : s.t/1000 + 3);
  v.ontimeupdate = () => { if (v.currentTime >= end) { v.pause(); stop(); } };
  v.play();
};
document.addEventListener('keydown', e => {
  if (e.key === 'ArrowRight') $('next').click();
  if (e.key === 'ArrowLeft') $('prev').click();
  if (e.key === 'Escape') stop();
});
render();
</script>
</body></html>`)
	if err := os.WriteFile(outPath, []byte(b.String()), 0o644); err != nil {
		return false, err
	}
	return !separate, nil
}

func jsonSteps(s []stepJS) string {
	var b strings.Builder
	b.WriteString("[\n")
	for i, st := range s {
		b.WriteString(`{"title":` + strconv.Quote(st.Title) + `,"detail":` + strconv.Quote(st.Det) +
			`,"img":` + strconv.Quote(st.Img) +
			`,"x":` + f(st.X) + `,"y":` + f(st.Y) + `,"w":` + f(st.W) + `,"h":` + f(st.H) +
			`,"t":` + f(st.T) + `}`)
		if i < len(s)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String()
}

func f(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) }

func esc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
