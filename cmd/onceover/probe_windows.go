//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/window"
)

// cmdProbe is the evidence behind what the recorder knows about a control. It
// is not part of the app a person uses: it is how a Windows run shows what the
// accessibility tree said about a real field, and what the recorder wrote into
// the take when someone typed into it, instead of the code saying it works.
//
// Two modes, because there are two questions:
//
//	probe --ask 620,412              what does the tree say is at that point
//	probe --click 620,412 --type acme   click there, type, and print the events
func cmdProbe(args []string) {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	ask := fs.String("ask", "", "print what the accessibility tree says at x,y")
	click := fs.String("click", "", "click at x,y through the real input path")
	text := fs.String("type", "", "type this after the click")
	move := fs.String("move", "", "move the pointer to x,y after the click, without clicking again")
	take := fs.String("take", "", "write the recorded events into this directory as events.jsonl")
	wait := fs.Float64("wait", 1.5, "seconds to let the tree answer")
	_ = fs.Parse(args)

	// The recorder makes the process DPI aware before anything else, and a
	// rectangle is only in the same space as a captured frame because of it. A
	// probe that did not do the same would report rectangles the recorder would
	// never see.
	window.MakeDPIAware()
	// The space every rectangle below is in, said once and at the top, because a
	// rectangle is only meaningful next to the DPI the process thinks it is
	// drawing at - and a proof that does not say which space it measured in is
	// a proof that silently weakens on exactly the machines where it matters.
	if a, dpi, err := window.DPIAt(0, 0); err == nil {
		fmt.Printf("dpi process=%s monitor=%d\n", a, dpi)
	} else {
		fmt.Printf("dpi unknown: %v\n", err)
	}

	if *ask != "" {
		x, y, err := parsePoint(*ask)
		if err != nil {
			fatal("probe: " + err.Error())
		}
		c := window.Inspect(x, y)
		// Both interfaces, on their own lines, in a shape a script can match:
		// which one answered and what it said are the whole point of asking.
		fmt.Printf("ask %d,%d: msaa name=%q role=%d state=0x%08x protected=%t ok=%t\n",
			x, y, c.MSAAName, c.MSAARole, uint32(c.MSAAState), c.MSAAState&stateProtected != 0, c.MSAAOK)
		// isPassword, not password: a line that says password= is masked out of
		// a runner's log, and the whole point of printing it is that a reader
		// can see it.
		fmt.Printf("ask %d,%d: uia name=%q type=%d isPassword=%t rect=%s seen=%t err=%q\n",
			x, y, c.UIAName, c.UIAType, c.UIAPassword, rectString(c.Rect), c.UIASeen, c.UIAErr)
		return
	}

	if *click == "" {
		fatal("probe: --ask x,y or --click x,y is required")
	}
	x, y, err := parsePoint(*click)
	if err != nil {
		fatal("probe: " + err.Error())
	}

	rec, err := events.Start(0, 0)
	if err != nil {
		fatal("probe: " + err.Error())
	}
	time.Sleep(300 * time.Millisecond)
	events.SyntheticClick(x, y)
	time.Sleep(300 * time.Millisecond)
	if *move != "" {
		mx, my, err := parsePoint(*move)
		if err != nil {
			fatal("probe: " + err.Error())
		}
		events.MovePointer(mx, my)
		time.Sleep(150 * time.Millisecond)
	}
	for _, r := range *text {
		if vk, ok := keyFor(r); ok {
			events.SyntheticType(vk)
			time.Sleep(30 * time.Millisecond)
		}
	}
	// Long enough for the typing run to be flushed as one event and for the
	// tree's answer to come back.
	time.Sleep(time.Duration(*wait * float64(time.Second)))
	ev := rec.Stop()

	// The take file, written the way the recorder writes it. A proof that the
	// text of a withheld run does not reach the file has to read the file: the
	// span tests prove the pieces, this proves the product.
	if *take != "" {
		if err := os.MkdirAll(*take, 0o755); err != nil {
			fatal("probe: " + err.Error())
		}
		if err := model.SaveEvents(filepath.Join(*take, "events.jsonl"), ev); err != nil {
			fatal("probe: " + err.Error())
		}
		fmt.Printf("take: %s\n", filepath.Join(*take, "events.jsonl"))
	}

	clicks, types := 0, 0
	for _, e := range ev {
		switch e.Type {
		case "click":
			clicks++
			fmt.Printf("click %d,%d: %s\n", e.X, e.Y, describeEvent(e))
		case "type":
			types++
			fmt.Printf("type %q: %s\n", e.Text, describeEvent(e))
		}
	}
	if clicks == 0 || types == 0 {
		fmt.Printf("FAIL: %d clicks and %d typing runs were recorded\n", clicks, types)
		os.Exit(1)
	}
}

// stateProtected is STATE_SYSTEM_PROTECTED: what the older tree says about a
// control whose text must not be read back.
const stateProtected = 0x20000000

// rectString is a rectangle in one form, so no two lines print it two ways.
func rectString(r [4]int) string {
	if r == [4]int{} {
		return "none"
	}
	return fmt.Sprintf("%d,%d,%d,%d", r[0], r[1], r[2], r[3])
}

// describeEvent is the same line about an event the recorder wrote.
func describeEvent(e model.Event) string {
	out := fmt.Sprintf("name=%q", e.Name)
	if len(e.Rect) == 4 {
		out += fmt.Sprintf(" rect=%d,%d,%d,%d", e.Rect[0], e.Rect[1], e.Rect[2], e.Rect[3])
	} else {
		out += " rect=none"
	}
	if e.Type == "type" {
		if len(e.Field) == 4 {
			out += fmt.Sprintf(" field=%d,%d,%d,%d", e.Field[0], e.Field[1], e.Field[2], e.Field[3])
		} else {
			out += " field=none"
		}
		out += fmt.Sprintf(" sensitive=%t", e.Sens)
		if e.SensWhy != "" {
			out += fmt.Sprintf(" because=%q", e.SensWhy)
		}
	}
	return out
}

func parsePoint(s string) (int, int, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("%q is not x,y", s)
	}
	x, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not x,y", s)
	}
	y, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not x,y", s)
	}
	return x, y, nil
}

// keyFor is the virtual key code that types a character, for the letters,
// digits and space a proof types. Anything else is skipped rather than guessed.
func keyFor(r rune) (uint32, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return uint32(r - 'a' + 'A'), true
	case r >= 'A' && r <= 'Z':
		return uint32(r), true
	case r >= '0' && r <= '9':
		return uint32(r), true
	case r == ' ':
		return 0x20, true
	}
	return 0, false
}
