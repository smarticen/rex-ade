package board

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func sampleBoard() Snapshot {
	now := time.Date(2026, 12, 25, 10, 12, 30, 0, time.Local)
	return Snapshot{
		ProjectName: "commerce-platform", TaskSlug: "Checkout v2", TeamSource: "team.md", TeamScope: "session",
		ActiveCount: 3, TotalCount: 3, UpdatedAt: now,
		Members: []MemberStatus{
			{BlockID: "lead", Name: "architect", Alias: "@architect", Lead: true, Active: true, Harness: "codex", Role: "主控架构师", RexStatus: rex.StatusIdle},
			{BlockID: "worker", Name: "coder", Alias: "@coder", Active: true, Harness: "claude", Repo: "backend", Role: "开发", RexStatus: rex.StatusWorking, Pending: 2},
			{BlockID: "review", Name: "reviewer", Alias: "@reviewer", Active: true, Readonly: true, Harness: "codex", Role: "代码评审", RexStatus: rex.StatusBlocked},
		},
		Workflow: []WorkflowEdge{
			{From: "user", To: "architect", Active: true, Label: "Requirements"},
			{From: "architect", To: "coder", Active: true, Label: "Implementation", Recent: true},
			{From: "coder", To: "reviewer", Active: true, Bidirectional: true, Label: "Review"},
		},
		Recent: []ActivityItem{
			{From: "@coder", To: "@reviewer", Body: "Sent PR for review", CreatedAt: now},
			{From: "@architect", To: "@coder", Body: "Update the UI", Status: "queued", CreatedAt: now},
		},
		Repos: []RepoInfo{{Name: "backend", Branch: "main", ActiveRoles: []string{"@coder"}}, {Name: "frontend", Branch: "feat/cart"}},
	}
}

func TestSmallBoardPrioritizesBlockedMemberOverMailCount(t *testing.T) {
	s := sampleBoard()
	s.Members[2].Pending = 1
	v := viewport{canFocus: true, canManage: true}
	v.show(s)
	frame := v.draw(RenderOptions{Width: 20, Height: 12})
	for _, line := range strings.Split(frame, "\n") {
		if strings.Contains(line, "› @reviewer") && strings.Contains(line, "Blocked") {
			return
		}
	}
	t.Fatalf("pending count displaced blocking state:\n%s", frame)
}

func TestLongAliasesPreserveCriticalStatus(t *testing.T) {
	s := sampleBoard()
	s.Members[2].Alias = "@支付系统接口评审"
	v := viewport{canFocus: true, canManage: true}
	v.show(s)
	frame := v.draw(RenderOptions{Width: 20, Height: 12})
	if !strings.Contains(frame, "› @支付") || !strings.Contains(frame, "Blocked") ||
		v.input(terminal.Event{Key: terminal.KeyEnter}) != focus || v.selected != "review" {
		t.Fatalf("lost blocking state or pane identity\n%s", frame)
	}
}

func TestViewportKeyboardAndMouse(t *testing.T) {
	s := sampleBoard()
	v := viewport{canFocus: true, canManage: true}
	v.show(s)
	r := RenderOptions{Width: 20, Height: 12}
	frame := v.draw(r)
	for _, text := range []string{"@architect", "@coder", "› @reviewer", "Blocked", "✉2 Working", "↵ Focus", "m Explore", "?", "→", "Messages"} {
		if !strings.Contains(frame, text) {
			t.Fatalf("missing %q in narrow layout\n%s", text, frame)
		}
	}
	key := func(k terminal.KeyKind) command {
		return v.input(terminal.Event{Key: k})
	}
	if v.selected != "review" || key(terminal.KeyEnter) != focus {
		t.Fatalf("blocked member not focusable: %s", frame)
	}
	key(terminal.KeyUp)
	key(terminal.KeyUp)
	v.input(terminal.Event{Rune: 'j'})
	frame = v.draw(r)
	if v.selected != "worker" || !strings.Contains(frame, "› @coder") || key(terminal.KeyEnter) != focus {
		t.Fatalf("wrong selection after j\n%s", frame)
	}
	s.Members[0], s.Members[1] = s.Members[1], s.Members[0]
	v.show(s)
	frame = v.draw(r)
	if v.selected != "worker" || key(terminal.KeyEnter) != focus {
		t.Fatalf("selection lost on reordering\n%s", frame)
	}
	key(terminal.KeyDown)
	v.input(terminal.Event{Rune: 'k'})
	if v.selected != "worker" {
		t.Fatal("navigation keys disagree")
	}
	click := func(label string) command {
		t.Helper()
		for i, line := range strings.Split(frame, "\n") {
			if before, _, ok := strings.Cut(line, label); ok {
				return v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseLeftPress, MouseX: terminal.Width(before) + 1, MouseY: i + 1})
			}
		}
		t.Fatalf("button %q missing in\n%s", label, frame)
		return none
	}
	if click("@reviewer") != focus || v.selected != "review" || click("Explore") != manage || click("Messages") != none {
		t.Fatalf("mapped wrong action for visible label\n%s", frame)
	}
	click("↓")
	frame = v.draw(r)
	if v.offset == 0 || strings.Contains(frame, "↵ Focus") || key(terminal.KeyEnter) == focus || !strings.Contains(frame, "Workflow") ||
		!strings.Contains(frame, "↔") || !strings.Contains(frame, "1 blocked") {
		t.Fatalf("off-screen member still focusable\n%s", frame)
	}
	click("↑")
	v.draw(r)
	if v.offset != 0 || key(terminal.KeyEnter) != focus {
		t.Fatal("paging up failed")
	}
	key(terminal.KeyTab)
	frame = v.draw(r)
	if !strings.Contains(frame, "Messages") || strings.Contains(frame, "Members") {
		t.Fatalf("Tab did not advance to messages\n%s", frame)
	}
	key(terminal.KeyShiftTab)
	if v.offset != 0 {
		t.Fatalf("Shift+Tab did not return to top, offset=%d", v.offset)
	}
	v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseWheelDown})
	if v.offset != 3 {
		t.Fatalf("wheel scroll=%d", v.offset)
	}
	key(terminal.KeyEnd)
	if v.offset != v.limit {
		t.Fatal("end did not reach last row")
	}
	key(terminal.KeyHome)
	if v.offset != 0 || key(terminal.KeyCtrlC) != quit || v.input(terminal.Event{Rune: 'q'}) != quit ||
		v.input(terminal.Event{Rune: 'm'}) != manage || v.input(terminal.Event{Kind: terminal.EventPaste, Text: "qqm\r"}) != none {
		t.Fatal("unexpected keyboard handling")
	}
	v.canManage = false
	s.Offline = true
	v.show(s)
	frame = v.draw(r)
	if strings.Contains(frame, "Explore") || v.input(terminal.Event{Rune: 'm'}) != none || key(terminal.KeyEnter) != none {
		t.Fatalf("disabled actions exposed\n%s", frame)
	}
}

func TestViewportBoundsAndControlSafety(t *testing.T) {
	s := sampleBoard()
	malicious := "\x1b[2J\x1b]52;c;YQ==\a\r\n\t\u202e"
	s.TaskSlug = "重构 👩‍💻" + malicious
	s.Members[0].Alias = "@工程师" + malicious
	s.Members[1].Role = "验证" + malicious
	s.Recent[0].Body = "e\u0301" + malicious
	s.Repos[0].Branch = "界面" + malicious
	s.Workflow[0].To = "主控" + malicious
	v := viewport{canFocus: true, canManage: true}
	v.show(s)
	for _, width := range []int{1, 2, 4, 5, 6, 9, 12, 15, 16, 19, 20, 22, 24, 28, 30, 34, 39, 42, 60, 64, 71, 72, 100, 110, 200} {
		for _, height := range []int{1, 2, 3, 4, 5, 7, 10, 12, 20, 28, 32, 48} {
			r := RenderOptions{Width: width, Height: height}
			frame := v.draw(r)
			r.Color = true
			color := v.draw(r)
			if terminal.StripANSI(color) != frame || strings.ContainsAny(frame, "\x1b\a\r\t\u202e") || strings.Contains(color, "\x1b[2J") || strings.Contains(color, "\x1b]52") {
				t.Fatalf("unsafe or inconsistent frame %dx%d: %q %q", width, height, frame, color)
			}
			lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
			if len(lines) != height {
				t.Fatalf("height %d got %d\n%s", height, len(lines), frame)
			}
			for _, line := range lines {
				if terminal.Width(line) > width || !utf8.ValidString(line) {
					t.Fatalf("invalid line for width %d: %q", width, line)
				}
			}
			for _, hit := range v.hits {
				if hit.y < 1 || hit.y > height || hit.x1 < 1 || hit.x2 > width || hit.x2 < hit.x1 || strings.TrimSpace(lines[hit.y-1]) == "" {
					t.Fatalf("bad hit %+v at %dx%d\n%s", hit, width, height, frame)
				}
			}
		}
	}
}

func TestViewportScrollResizeAndRefresh(t *testing.T) {
	s := sampleBoard()
	v := viewport{canManage: true, canFocus: true}
	v.show(s)
	r := RenderOptions{Width: 25, Height: 5}
	v.draw(r)
	v.move(1)
	v.move(1)
	frame := v.draw(r)
	if !v.selectedVisible() || !strings.Contains(frame, "@reviewer") {
		t.Fatalf("did not scroll selection into view\n%s", frame)
	}
	v.input(terminal.Event{Kind: terminal.EventResize})
	frame = v.draw(RenderOptions{Width: 60, Height: 32})
	if v.offset != 0 || !strings.Contains(frame, "主控架构师") || !strings.Contains(frame, "feat/cart") || strings.Index(frame, "Update the UI") > strings.Index(frame, "Sent PR") {
		t.Fatalf("unexpected expanded frame\n%s", frame)
	}
	s.Members[2].Active = false
	s.Members[2].BlockID = ""
	v.show(s)
	v.draw(r)
	if v.selected != "worker" {
		t.Fatal("did not prioritize a pending message after the blocked pane left")
	}
	v.busy = true
	frame = v.draw(r)
	if v.input(terminal.Event{Key: terminal.KeyEnter}) == focus || v.input(terminal.Event{Rune: 'm'}) == manage || v.input(terminal.Event{Rune: 'q'}) != quit {
		t.Fatalf("busy state did not guard concurrent actions\n%s", frame)
	}
}

func TestFocusPriorityAndRefreshStability(t *testing.T) {
	s := sampleBoard()
	v := viewport{canFocus: true, canManage: true}
	r := RenderOptions{Width: 20, Height: 12}
	s.Members[1].Pending = 0
	s.Members[2].RexStatus = rex.StatusIdle
	v.show(s)
	frame := v.draw(r)
	if v.selected != "lead" || !strings.Contains(frame, "m Explore") {
		t.Fatalf("ordinary first selection\n%s", frame)
	}
	v.input(terminal.Event{Rune: 'j'})
	v.draw(r)
	s.Members[2].Phase = "failed"
	v.show(s)
	frame = v.draw(r)
	if v.selected != "worker" || !strings.Contains(frame, "Failed") || !strings.Contains(frame, "› @coder") ||
		v.input(terminal.Event{Key: terminal.KeyEnter}) != focus {
		t.Fatalf("refresh stole focus\n%s", frame)
	}
	v.selected = ""
	v.show(s)
	if v.selected != "review" {
		t.Fatal("failure overlooked on first selection")
	}
	s.StateError = "incomplete registry"
	v.show(s)
	frame = v.draw(r)
	if strings.Contains(frame, "Focus") || v.input(terminal.Event{Key: terminal.KeyEnter}) == focus ||
		!strings.Contains(frame, "! State") {
		t.Fatalf("unsafe state still actionable\n%s", frame)
	}
}

func TestWideColumnsHaveIndependentHitRegions(t *testing.T) {
	v := viewport{canFocus: true, canManage: true}
	v.show(sampleBoard())
	r := RenderOptions{Width: 100, Height: 24, Color: true}
	frame := v.draw(r)
	for _, tone := range []string{terminal.Selected, terminal.Canvas, terminal.Key, terminal.Good, terminal.Warn} {
		if !strings.Contains(frame, tone) {
			t.Fatalf("missing role %q", tone)
		}
	}
	_, highlight, _ := strings.Cut(frame, terminal.Selected)
	highlight, _, _ = strings.Cut(highlight, terminal.Reset)
	if strings.Count(frame, terminal.Selected) != 1 || strings.Contains(highlight, "\x1b") ||
		!strings.Contains(highlight, "› @reviewer") || !strings.Contains(highlight, "Blocked") {
		t.Fatalf("expected a single, monochrome selection: %q", highlight)
	}
	for _, clutter := range []string{" ADE ", "│", terminal.Surface, terminal.SelectionBG, "1 blocked", "1 working"} {
		if strings.Contains(frame, clutter) {
			t.Fatalf("redundant decoration or summary %q in %q", clutter, frame)
		}
	}
	lines := strings.Split(terminal.StripANSI(frame), "\n")
	click := func(x, y int) command {
		return v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseLeftPress, MouseX: x, MouseY: y})
	}
	found := false
	for i, line := range lines {
		if left, _, ok := strings.Cut(line, "@architect → @coder"); ok && strings.Contains(line, "Queued") {
			found = true
			end := terminal.Width(left)
			if click(end+1, i+1) != none || click(end-3, i+1) != none || v.selected != "review" {
				t.Fatalf("message or separator changed selection\n%s", line)
			}
			if click(4, i+4) != focus || v.selected != "review" || click(4, i+1) != focus || v.selected != "lead" {
				t.Fatalf("member or metadata not clickable\n%s", line)
			}
		}
	}
	if !found {
		t.Fatalf("no parallel activity\n%s", terminal.StripANSI(frame))
	}
	frame = terminal.StripANSI(v.draw(r))
	for label, want := range map[string]command{"↵ Focus": focus, "m Explore": manage, "? Actions": none} {
		prefix, _, ok := strings.Cut(frame, label)
		before := strings.Split(prefix, "\n")
		start := terminal.Width(before[len(before)-1]) + 1
		for _, x := range []int{start, start + terminal.Width(label) - 1} {
			if !ok || click(x, len(before)) != want || (label == "? Actions") != (v.menu != nil) {
				t.Fatalf("wrong action at %q cell %d\n%s", label, x, frame)
			}
			if v.menu != nil {
				v.input(terminal.Event{Key: terminal.KeyEsc})
				v.draw(r)
			}
		}
	}
}

func TestPageActionsMatchTabAndResetOnResize(t *testing.T) {
	v := viewport{canFocus: true, canManage: true}
	v.show(sampleBoard())
	r := RenderOptions{Width: 39, Height: 18}
	v.draw(r)
	v.input(terminal.Event{Rune: '?'})
	frame := v.draw(r)
	var jump target
	for _, hit := range v.hits {
		if hit.command == nextSection {
			jump = hit
		}
	}
	if jump.command != nextSection || !strings.Contains(frame, "Next section") || !strings.Contains(frame, "Tab") {
		t.Fatalf("missing section control\n%s", frame)
	}
	v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseLeftPress, MouseX: jump.x1, MouseY: jump.y})
	offset := v.offset
	v.input(terminal.Event{Key: terminal.KeyHome})
	v.input(terminal.Event{Key: terminal.KeyTab})
	if offset == 0 || offset != v.offset {
		t.Fatalf("mouse offset %d, Tab offset %d", offset, v.offset)
	}
	v.input(terminal.Event{Kind: terminal.EventResize})
	v.draw(RenderOptions{Width: 10, Height: 4})
	if cmd := v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseLeftPress, MouseX: jump.x1, MouseY: jump.y}); cmd != none {
		t.Fatal("stale control after resize")
	}
}

func TestActionsKeyboardMouseAndInvalidation(t *testing.T) {
	s := sampleBoard()
	v := viewport{canManage: true, canFocus: true}
	v.show(s)
	r := RenderOptions{Width: 20, Height: 12}
	var frame string
	draw := func() { frame = v.draw(r) }
	click := func(text string) command {
		t.Helper()
		for i, line := range strings.Split(frame, "\n") {
			if prefix, _, ok := strings.Cut(line, text); ok {
				return v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseLeftPress,
					MouseX: terminal.Width(prefix) + 1, MouseY: i + 1})
			}
		}
		t.Fatalf("no %q in\n%s", text, frame)
		return none
	}
	open := func() {
		t.Helper()
		draw()
		if click("?") != none || v.menu == nil {
			t.Fatalf("menu did not open\n%s", frame)
		}
		draw()
	}
	open()
	for _, want := range []string{"› Focus @reviewer", "Task Explorer", "Next section", "Refresh", "Quit", "Esc Back"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("missing %q\n%s", want, frame)
		}
	}
	if click("Refresh") != refresh || v.menu != nil {
		t.Fatal("refresh shortcut did not run")
	}
	open()
	click("j ↓")
	draw()
	if !strings.Contains(frame, "› Task Explorer") {
		t.Fatalf("mouse did not move selection\n%s", frame)
	}
	click("k ↑")
	draw()
	if !strings.Contains(frame, "› Focus @reviewer") {
		t.Fatalf("mouse did not return to selected member\n%s", frame)
	}
	v.input(terminal.Event{Rune: 'j'})
	draw()
	if !strings.Contains(frame, "› Task Explorer") || click("↵ Run") != manage || v.menu != nil || v.selected != "review" {
		t.Fatalf("action navigation altered member selection or dispatched the wrong target\n%s", frame)
	}
	open()
	if click("Focus @reviewer") != focus || v.selected != "review" {
		t.Fatalf("lost focus target\n%s", frame)
	}
	open()
	if click("Page down") != none || v.offset == 0 {
		t.Fatal("page command did not scroll")
	}
	offset := v.offset
	open()
	if strings.Contains(frame, "Focus") || !strings.Contains(frame, "Page up") || click("Esc Back") != none || v.menu != nil || v.offset != offset {
		t.Fatalf("offscreen target or scroll changed\n%s", frame)
	}
	v.input(terminal.Event{Key: terminal.KeyHome})
	open()
	s.Members[2].Active = false
	s.Members[2].BlockID = ""
	v.show(s)
	draw()
	if strings.Contains(frame, "Focus") || !strings.Contains(frame, "› Refresh") || v.input(terminal.Event{Key: terminal.KeyEnter}) != refresh {
		t.Fatalf("menu rebound the disappearing target\n%s", frame)
	}
	v.canManage = false
	s.Offline = true
	v.show(s)
	open()
	if strings.Contains(frame, "Focus") || strings.Contains(frame, "Explorer") || click("Quit") != quit {
		t.Fatalf("disabled actions appeared or quit disappeared\n%s", frame)
	}
}

func TestActionMenuRemainsBoundedAndScrollable(t *testing.T) {
	v := viewport{canFocus: true, canManage: true}
	v.show(sampleBoard())
	r := RenderOptions{Width: 20, Height: 5}
	v.draw(r)
	v.input(terminal.Event{Rune: '?'})
	v.draw(r)
	v.input(terminal.Event{Key: terminal.KeyEnd})
	frame := v.draw(r)
	if !strings.Contains(frame, "› Quit") {
		t.Fatalf("last action was not revealed\n%s", frame)
	}
	v.input(terminal.Event{Kind: terminal.EventMouse, Mouse: terminal.MouseWheelUp})
	frame = v.draw(r)
	if !strings.Contains(frame, "› Refresh") {
		t.Fatalf("wheel did not navigate the menu\n%s", frame)
	}
	for _, width := range []int{1, 2, 3, 4, 5, 8, 12, 20, 26, 39, 75, 110, 200} {
		for _, height := range []int{1, 2, 3, 4, 5, 12, 18, 28} {
			v.input(terminal.Event{Kind: terminal.EventResize})
			r := RenderOptions{Width: width, Height: height}
			plain := v.draw(r)
			r.Color = true
			color := v.draw(r)
			lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
			if plain != terminal.StripANSI(color) || len(lines) != height {
				t.Fatalf("menu changed at %dx%d\n%q\n%q", width, height, plain, color)
			}
			for _, line := range lines {
				if terminal.Width(line) > width {
					t.Fatalf("menu exceeds %d: %q", width, line)
				}
			}
			for _, hit := range v.hits {
				if hit.y < 1 || hit.y > height || hit.x1 < 1 || hit.x2 > width || hit.x2 < hit.x1 || strings.TrimSpace(lines[hit.y-1]) == "" {
					t.Fatalf("bad menu hit %+v at %dx%d\n%s", hit, width, height, plain)
				}
			}
		}
	}
}
