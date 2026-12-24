package team

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
)

// LayoutConfig controls pane concurrency, workflow board, and worktree defaults for a project's ADE session.
type LayoutConfig struct {
	Mode            string // "sidebar" (default) | "tabs"
	MaxPanes        int    // max concurrent sidebar worker panes (default 3)
	DefaultWorktree bool   // whether new tasks create git worktrees by default
	Board           *bool  // nil defaults to true (show leftmost workflow pane on start)
	BoardRatio      int    // width percentage of leftmost workflow pane (0 defaults to 22; range 10..45)
}

// ShowBoard reports whether rex-ade start should open the leftmost collaboration workflow pane.
func (l LayoutConfig) ShowBoard() bool {
	if l.Board == nil {
		return true
	}
	return *l.Board
}

// EffectiveBoardRatio returns the workflow pane width percentage, defaulting to 22.
func (l LayoutConfig) EffectiveBoardRatio() int {
	if l.BoardRatio <= 0 {
		return 22
	}
	return l.BoardRatio
}

// WorkflowStep describes a standardized collaboration route between user/members in team.md.
type WorkflowStep struct {
	From          string // "user" | member name
	To            string // "user" | "all" | member name
	Bidirectional bool   // true for <->, false for ->
	Label         string // optional concise collaboration description
}

// Format renders a WorkflowStep in canonical arrow syntax.
func (w WorkflowStep) Format() string {
	arrow := " -> "
	if w.Bidirectional {
		arrow = " <-> "
	}
	out := w.From + arrow + w.To
	if w.Label != "" {
		out += ": " + w.Label
	}
	return out
}

func normalizeEndpoint(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if strings.EqualFold(s, "user") {
		return "user"
	}
	if strings.EqualFold(s, "all") {
		return "all"
	}
	return s
}

// ParseWorkflowStep parses arrow syntax such as "architect -> coder: assign & scope"
// or "coder <-> reviewer: discuss & review" (supports ->, <->, →, ↔ and optional : or | label).
func ParseWorkflowStep(raw string) (WorkflowStep, error) {
	s := strings.TrimSpace(unquoteYAML(raw))
	if s == "" {
		return WorkflowStep{}, fmt.Errorf("empty workflow step")
	}

	var arrow string
	var bidir bool
	idx := -1
	for _, cand := range []struct {
		sym   string
		bidir bool
	}{
		{"<->", true},
		{"↔", true},
		{"->", false},
		{"→", false},
	} {
		if pos := strings.Index(s, cand.sym); pos >= 0 {
			arrow = cand.sym
			bidir = cand.bidir
			idx = pos
			break
		}
	}
	if idx < 0 {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: expected '->' or '<->'", raw)
	}

	from := normalizeEndpoint(s[:idx])
	rhs := strings.TrimSpace(s[idx+len(arrow):])
	toRaw := rhs
	label := ""

	sepIdx := -1
	for i := 0; i < len(rhs); i++ {
		if rhs[i] == ':' || rhs[i] == '|' {
			sepIdx = i
			break
		}
	}
	if sepIdx >= 0 {
		toRaw = rhs[:sepIdx]
		label = strings.TrimSpace(rhs[sepIdx+1:])
	}
	to := normalizeEndpoint(toRaw)
	if from == "" || to == "" {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: missing endpoint", raw)
	}
	if strings.ContainsAny(from, " \t") || strings.ContainsAny(to, " \t") {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: endpoint cannot contain spaces", raw)
	}
	return WorkflowStep{
		From:          from,
		To:            to,
		Bidirectional: bidir,
		Label:         label,
	}, nil
}

// Member defines a configurable agent role in team.md.
type Member struct {
	Name       string
	Harness    string // must be registered in harnesses.toml & installed locally
	Model      string
	Reasoning  string // low | medium | high | xhigh
	Permission string // readonly | auto | full (defaults to full/auto to avoid approval fatigue)
	Lifecycle  string // teammate | ephemeral
	Worktree   string // inherit | isolated
	Repo       string // optional relative sub-repo path in multi-repo workspaces (e.g. "backend")
	Readonly   bool
	Role       string
}

// Team represents a parsed local team.md (YAML frontmatter + Markdown collaboration protocol).
type Team struct {
	Version  int
	Layout   LayoutConfig
	Lead     string
	Members  map[string]Member
	Workflow []WorkflowStep
	Body     string // Markdown collaboration guidelines readable by lead & worker agents
}

// EffectiveWorkflow returns the explicit workflow steps from team.md, or synthesizes
// a sensible default collaboration flow (returning inferred=true) when none are defined.
func (t *Team) EffectiveWorkflow() ([]WorkflowStep, bool) {
	if len(t.Workflow) > 0 {
		out := make([]WorkflowStep, len(t.Workflow))
		copy(out, t.Workflow)
		return out, false
	}
	var steps []WorkflowStep
	if t.Lead != "" {
		steps = append(steps, WorkflowStep{
			From:  "user",
			To:    t.Lead,
			Label: "requirements",
		})
	}
	names := make([]string, 0, len(t.Members))
	for name := range t.Members {
		if name != t.Lead {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if t.Lead != "" {
		for _, name := range names {
			label := strings.TrimSpace(t.Members[name].Role)
			if label == "" {
				label = "collaborate"
			}
			steps = append(steps, WorkflowStep{
				From:  t.Lead,
				To:    name,
				Label: label,
			})
		}
	}
	if _, hasCoder := t.Members["coder"]; hasCoder {
		if _, hasReviewer := t.Members["reviewer"]; hasReviewer {
			steps = append(steps, WorkflowStep{
				From:          "coder",
				To:            "reviewer",
				Bidirectional: true,
				Label:         "discuss & review",
			})
		}
	}
	return steps, true
}

// DefaultTeam constructs a valid Team using only harnesses actually installed on the local machine.
func DefaultTeam(reg *config.HarnessRegistry) (*Team, error) {
	installed := reg.InstalledNames()
	if len(installed) == 0 {
		return nil, fmt.Errorf("no supported agent CLI found on PATH (supported: codex, claude, agy, dsh, opencode, pi)")
	}

	pick := func(preferred ...string) config.Harness {
		for _, p := range preferred {
			if st, err := reg.CheckInstalled(p); err == nil && st.Installed {
				return st.Harness
			}
		}
		h, _ := reg.Resolve(installed[0])
		return h
	}

	leadH := pick("codex", "claude", "agy", "dsh", "opencode", "pi")
	coderH := pick("claude", "dsh", "codex", "opencode", "pi", "agy")
	reviewH := pick("codex", "claude", "dsh", "agy", "opencode", "pi")

	t := &Team{
		Version: 1,
		Layout: LayoutConfig{
			Mode:            "sidebar",
			MaxPanes:        3,
			DefaultWorktree: false,
			BoardRatio:      22,
		},
		Lead: "architect",
		Members: map[string]Member{
			"architect": {
				Name:       "architect",
				Harness:    leadH.Name,
				Model:      leadH.DefaultModel,
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "teammate",
				Worktree:   "inherit",
				Role:       "主控架构师与任务调度者",
			},
			"coder": {
				Name:       "coder",
				Harness:    coderH.Name,
				Model:      coderH.DefaultModel,
				Reasoning:  "medium",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Worktree:   "inherit",
				Role:       "功能实现与单元测试",
			},
			"reviewer": {
				Name:       "reviewer",
				Harness:    reviewH.Name,
				Model:      reviewH.DefaultModel,
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Worktree:   "inherit",
				Readonly:   true,
				Role:       "代码评审与边界问题审计",
			},
		},
		Workflow: []WorkflowStep{
			{From: "user", To: "architect", Label: "requirements & delivery"},
			{From: "architect", To: "coder", Label: "assign & scope"},
			{From: "architect", To: "reviewer", Label: "review criteria"},
			{From: "coder", To: "reviewer", Bidirectional: true, Label: "discuss & review"},
			{From: "reviewer", To: "architect", Label: "review verdict"},
		},
		Body: DefaultBody(),
	}
	return t, nil
}

// DefaultBody returns the default Markdown collaboration guide for the lead agent.
func DefaultBody() string {
	return `# 团队协作协议

## 主控职责
- 你是当前项目的唯一人工对接入口。收到需求后先拆解任务，按专长通过 ` + "`rex-ade spawn @<member>`" + ` 拉起成员，再通过 ` + "`rex-ade send @<member> \"...\" --expect-reply`" + ` 派发任务。
- 你可以根据项目实际需要直接编辑 ` + "`$REX_ADE_TEAM_FILE`" + `（或调用 ` + "`rex-ade team member set`" + `）增删成员、指定子仓库 ` + "`repo`" + `、调整模型、推理级别和权限（` + "`full` / `auto` / `readonly`" + `），修改后运行 ` + "`rex-ade team validate`" + ` 校验生效。

## 汇报与验收规范
- 成员完成任务后必须使用 ` + "`rex-ade reply <msg_id> \"...\"`" + ` 返回改动摘要、涉及文件和验证结果。
- 关键改动合并前，优先派发评审成员检查并发安全、边界条件与测试覆盖。
`
}

// Load reads and parses a team.md file from disk.
func Load(path string) (*Team, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}

// Parse parses a team.md document consisting of YAML frontmatter (--- ... ---) and Markdown body.
func Parse(content string) (*Team, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return nil, fmt.Errorf("team.md must start with YAML frontmatter delimited by ---")
	}
	rest := content[4:]
	endIdx := strings.Index(rest, "\n---\n")
	var front, body string
	if endIdx >= 0 {
		front = rest[:endIdx]
		body = strings.TrimLeft(rest[endIdx+5:], "\n")
	} else if strings.HasSuffix(rest, "\n---") {
		front = rest[:len(rest)-4]
		body = ""
	} else {
		return nil, fmt.Errorf("unterminated YAML frontmatter (missing closing ---)")
	}

	t := &Team{
		Version: 1,
		Layout: LayoutConfig{
			Mode:     "sidebar",
			MaxPanes: 3,
		},
		Members: map[string]Member{},
		Body:    body,
	}

	lines := strings.Split(front, "\n")
	section := ""
	currentMember := ""

	for i, rawLine := range lines {
		lineNo := i + 2
		clean := stripYAMLComment(rawLine)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		indent := countLeadingSpaces(clean)
		trimmed := strings.TrimSpace(clean)

		if section == "workflow" && indent >= 2 {
			if strings.HasPrefix(trimmed, "- ") {
				item := strings.TrimSpace(trimmed[2:])
				if key, val, ok := parseWorkflowField(item); ok {
					step := WorkflowStep{}
					if err := applyWorkflowField(&step, key, val, lineNo); err != nil {
						return nil, err
					}
					t.Workflow = append(t.Workflow, step)
				} else {
					step, err := ParseWorkflowStep(item)
					if err != nil {
						return nil, fmt.Errorf("line %d: %w", lineNo, err)
					}
					t.Workflow = append(t.Workflow, step)
				}
				continue
			}
			if indent >= 4 && len(t.Workflow) > 0 {
				key, val, ok := parseWorkflowField(trimmed)
				if !ok {
					return nil, fmt.Errorf("line %d: invalid workflow field %q", lineNo, trimmed)
				}
				if err := applyWorkflowField(&t.Workflow[len(t.Workflow)-1], key, val, lineNo); err != nil {
					return nil, err
				}
				continue
			}
			return nil, fmt.Errorf("line %d: expected '- from -> to' item in workflow", lineNo)
		}

		colon := strings.IndexByte(trimmed, ':')
		if colon < 0 {
			return nil, fmt.Errorf("line %d: expected 'key: value' in frontmatter", lineNo)
		}
		key := strings.TrimSpace(trimmed[:colon])
		val := strings.TrimSpace(trimmed[colon+1:])

		switch indent {
		case 0:
			currentMember = ""
			switch key {
			case "version":
				v, err := strconv.Atoi(unquoteYAML(val))
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid version %q", lineNo, val)
				}
				t.Version = v
				section = ""
			case "lead":
				t.Lead = strings.TrimPrefix(unquoteYAML(val), "@")
				section = ""
			case "layout":
				section = "layout"
			case "members":
				section = "members"
			case "workflow":
				section = "workflow"
			default:
				section = ""
			}
		case 2:
			switch section {
			case "layout":
				switch key {
				case "mode":
					t.Layout.Mode = unquoteYAML(val)
				case "max_panes":
					n, err := strconv.Atoi(unquoteYAML(val))
					if err != nil || n < 1 {
						return nil, fmt.Errorf("line %d: max_panes must be a positive integer", lineNo)
					}
					t.Layout.MaxPanes = n
				case "default_worktree":
					b, err := strconv.ParseBool(unquoteYAML(val))
					if err != nil {
						return nil, fmt.Errorf("line %d: invalid bool for default_worktree", lineNo)
					}
					t.Layout.DefaultWorktree = b
				case "board":
					b, err := strconv.ParseBool(unquoteYAML(val))
					if err != nil {
						return nil, fmt.Errorf("line %d: invalid bool for board", lineNo)
					}
					t.Layout.Board = &b
				case "board_ratio":
					n, err := strconv.Atoi(unquoteYAML(val))
					if err != nil {
						return nil, fmt.Errorf("line %d: invalid int for board_ratio", lineNo)
					}
					t.Layout.BoardRatio = n
				}
			case "members":
				currentMember = strings.TrimPrefix(key, "@")
				if _, ok := t.Members[currentMember]; !ok {
					t.Members[currentMember] = Member{
						Name:       currentMember,
						Permission: "full",
						Lifecycle:  "ephemeral",
						Worktree:   "inherit",
					}
				}
			}
		default:
			if section == "members" && currentMember != "" && indent >= 4 {
				m := t.Members[currentMember]
				v := unquoteYAML(val)
				switch key {
				case "harness":
					m.Harness = v
				case "model":
					m.Model = v
				case "reasoning":
					m.Reasoning = v
				case "permission":
					m.Permission = v
				case "lifecycle":
					m.Lifecycle = v
				case "worktree":
					m.Worktree = v
				case "repo":
					m.Repo = v
				case "readonly":
					b, err := strconv.ParseBool(v)
					if err != nil {
						return nil, fmt.Errorf("line %d: invalid bool for readonly", lineNo)
					}
					m.Readonly = b
				case "role":
					m.Role = v
				}
				t.Members[currentMember] = m
			}
		}
	}

	return t, nil
}

func parseWorkflowField(s string) (string, string, bool) {
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return "", "", false
	}
	key := strings.TrimSpace(s[:colon])
	switch key {
	case "from", "to", "label", "via", "note", "bidirectional", "mode":
		return key, strings.TrimSpace(s[colon+1:]), true
	default:
		return "", "", false
	}
}

func applyWorkflowField(step *WorkflowStep, key, val string, lineNo int) error {
	v := unquoteYAML(val)
	switch key {
	case "from":
		step.From = normalizeEndpoint(v)
	case "to":
		step.To = normalizeEndpoint(v)
	case "label", "via", "note":
		step.Label = v
	case "bidirectional":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("line %d: invalid bool for bidirectional", lineNo)
		}
		step.Bidirectional = b
	case "mode":
		switch strings.ToLower(v) {
		case "bidirectional", "both", "<->", "↔":
			step.Bidirectional = true
		case "directed", "oneway", "one-way", "->", "→":
			step.Bidirectional = false
		default:
			return fmt.Errorf("line %d: invalid workflow mode %q", lineNo, v)
		}
	}
	return nil
}

// Render serializes Team back to a clean team.md string preserving the Markdown body.
func (t *Team) Render() string {
	var sb strings.Builder
	sb.WriteString("---\n")
	if t.Version <= 0 {
		t.Version = 1
	}
	fmt.Fprintf(&sb, "version: %d\n", t.Version)
	sb.WriteString("layout:\n")
	mode := t.Layout.Mode
	if mode == "" {
		mode = "sidebar"
	}
	maxPanes := t.Layout.MaxPanes
	if maxPanes <= 0 {
		maxPanes = 3
	}
	fmt.Fprintf(&sb, "  mode: %s\n", mode)
	fmt.Fprintf(&sb, "  max_panes: %d\n", maxPanes)
	fmt.Fprintf(&sb, "  default_worktree: %t\n", t.Layout.DefaultWorktree)
	if t.Layout.Board != nil && !*t.Layout.Board {
		sb.WriteString("  board: false\n")
	}
	if t.Layout.BoardRatio > 0 {
		fmt.Fprintf(&sb, "  board_ratio: %d\n", t.Layout.BoardRatio)
	}
	fmt.Fprintf(&sb, "lead: %s\n", t.Lead)
	sb.WriteString("members:\n")

	names := make([]string, 0, len(t.Members))
	for name := range t.Members {
		names = append(names, name)
	}
	sort.Strings(names)
	if t.Lead != "" {
		for i, n := range names {
			if n == t.Lead && i > 0 {
				copy(names[1:i+1], names[0:i])
				names[0] = t.Lead
				break
			}
		}
	}

	for _, name := range names {
		m := t.Members[name]
		fmt.Fprintf(&sb, "  %s:\n", name)
		fmt.Fprintf(&sb, "    harness: %s\n", m.Harness)
		if m.Model != "" {
			fmt.Fprintf(&sb, "    model: %s\n", m.Model)
		}
		if m.Reasoning != "" {
			fmt.Fprintf(&sb, "    reasoning: %s\n", m.Reasoning)
		}
		if m.Permission != "" {
			fmt.Fprintf(&sb, "    permission: %s\n", m.Permission)
		}
		lifecycle := m.Lifecycle
		if lifecycle == "" {
			lifecycle = "ephemeral"
		}
		fmt.Fprintf(&sb, "    lifecycle: %s\n", lifecycle)
		if m.Worktree != "" {
			fmt.Fprintf(&sb, "    worktree: %s\n", m.Worktree)
		}
		if m.Repo != "" {
			fmt.Fprintf(&sb, "    repo: %s\n", m.Repo)
		}
		if m.Readonly {
			sb.WriteString("    readonly: true\n")
		}
		if m.Role != "" {
			fmt.Fprintf(&sb, "    role: %s\n", m.Role)
		}
	}
	if len(t.Workflow) > 0 {
		sb.WriteString("workflow:\n")
		for _, step := range t.Workflow {
			fmt.Fprintf(&sb, "  - %s\n", strconv.Quote(step.Format()))
		}
	}
	sb.WriteString("---\n\n")
	sb.WriteString(strings.TrimLeft(t.Body, "\n"))
	if !strings.HasSuffix(t.Body, "\n") {
		sb.WriteString("\n")
	}
	return sb.String()
}

// ValidationIssue describes a single validation error or warning.
type ValidationIssue struct {
	Field   string
	Message string
}

func (v ValidationIssue) String() string {
	return fmt.Sprintf("%s: %s", v.Field, v.Message)
}

// Validate checks schema integrity, harness whitelist membership, and local binary installation.
func (t *Team) Validate(reg *config.HarnessRegistry) []ValidationIssue {
	var issues []ValidationIssue
	if t.Layout.Mode != "" && t.Layout.Mode != "sidebar" && t.Layout.Mode != "tabs" {
		issues = append(issues, ValidationIssue{
			Field:   "layout.mode",
			Message: fmt.Sprintf("must be 'sidebar' or 'tabs', got %q", t.Layout.Mode),
		})
	}
	if t.Layout.MaxPanes < 1 || t.Layout.MaxPanes > 12 {
		issues = append(issues, ValidationIssue{
			Field:   "layout.max_panes",
			Message: fmt.Sprintf("must be between 1 and 12, got %d", t.Layout.MaxPanes),
		})
	}
	if t.Layout.BoardRatio != 0 && (t.Layout.BoardRatio < 10 || t.Layout.BoardRatio > 45) {
		issues = append(issues, ValidationIssue{
			Field:   "layout.board_ratio",
			Message: fmt.Sprintf("must be between 10 and 45, got %d", t.Layout.BoardRatio),
		})
	}
	if len(t.Members) == 0 {
		issues = append(issues, ValidationIssue{
			Field:   "members",
			Message: "at least one member must be defined",
		})
	}
	if t.Lead == "" {
		issues = append(issues, ValidationIssue{
			Field:   "lead",
			Message: "lead member is required",
		})
	} else if _, ok := t.Members[t.Lead]; !ok {
		issues = append(issues, ValidationIssue{
			Field:   "lead",
			Message: fmt.Sprintf("lead %q is not defined in members", t.Lead),
		})
	}

	validReason := map[string]bool{"": true, "low": true, "medium": true, "high": true, "xhigh": true}
	validPerm := map[string]bool{"collaborate": true, "native": true, "": true, "readonly": true, "auto": true, "full": true}
	validLife := map[string]bool{"": true, "teammate": true, "ephemeral": true}
	validWT := map[string]bool{"": true, "inherit": true, "isolated": true}

	names := make([]string, 0, len(t.Members))
	for k := range t.Members {
		names = append(names, k)
	}
	sort.Strings(names)

	for _, name := range names {
		m := t.Members[name]
		prefix := "members." + name
		if m.Harness == "" {
			issues = append(issues, ValidationIssue{Field: prefix + ".harness", Message: "harness is required"})
		} else if reg != nil {
			st, err := reg.CheckInstalled(m.Harness)
			if err != nil {
				issues = append(issues, ValidationIssue{Field: prefix + ".harness", Message: err.Error()})
			} else if !st.Installed {
				issues = append(issues, ValidationIssue{
					Field:   prefix + ".harness",
					Message: fmt.Sprintf("harness %q (binary %q) is supported but not installed locally", st.Harness.Name, st.Harness.Bin),
				})
			}
		}
		if !validReason[m.Reasoning] {
			issues = append(issues, ValidationIssue{
				Field:   prefix + ".reasoning",
				Message: fmt.Sprintf("must be one of low|medium|high|xhigh, got %q", m.Reasoning),
			})
		}
		if !validPerm[m.Permission] {
			issues = append(issues, ValidationIssue{
				Field:   prefix + ".permission",
				Message: fmt.Sprintf("must be one of collaborate|native|readonly|auto|full, got %q", m.Permission),
			})
		}
		if !validLife[m.Lifecycle] {
			issues = append(issues, ValidationIssue{
				Field:   prefix + ".lifecycle",
				Message: fmt.Sprintf("must be teammate or ephemeral, got %q", m.Lifecycle),
			})
		}
		if !validWT[m.Worktree] {
			issues = append(issues, ValidationIssue{
				Field:   prefix + ".worktree",
				Message: fmt.Sprintf("must be inherit or isolated, got %q", m.Worktree),
			})
		}
	}

	for i, step := range t.Workflow {
		prefix := fmt.Sprintf("workflow[%d]", i)
		if step.From == "" {
			issues = append(issues, ValidationIssue{Field: prefix + ".from", Message: "source endpoint is required"})
		} else if step.From == "all" {
			issues = append(issues, ValidationIssue{Field: prefix + ".from", Message: "'all' cannot be a workflow source"})
		} else if step.From != "user" {
			if _, ok := t.Members[step.From]; !ok {
				issues = append(issues, ValidationIssue{Field: prefix + ".from", Message: fmt.Sprintf("member %q is not defined in members", step.From)})
			}
		}
		if step.To == "" {
			issues = append(issues, ValidationIssue{Field: prefix + ".to", Message: "target endpoint is required"})
		} else if step.To != "user" && step.To != "all" {
			if _, ok := t.Members[step.To]; !ok {
				issues = append(issues, ValidationIssue{Field: prefix + ".to", Message: fmt.Sprintf("member %q is not defined in members", step.To)})
			}
		}
		if step.From != "" && step.From == step.To {
			issues = append(issues, ValidationIssue{Field: prefix, Message: fmt.Sprintf("self-loop on %q is not allowed", step.From)})
		}
		if step.Bidirectional && step.To == "all" {
			issues = append(issues, ValidationIssue{Field: prefix, Message: "bidirectional workflow cannot target 'all'"})
		}
	}
	return issues
}

// SaveWithSnapshot atomically writes team.md and snapshots the previous version (if any)
// so human users can undo accidental edits made by the lead agent.
func SaveWithSnapshot(paths config.Paths, projectKey, teamFile string, t *Team) error {
	if err := paths.EnsureDirs(); err != nil {
		return err
	}
	if prev, err := os.ReadFile(teamFile); err == nil && len(prev) > 0 {
		snapDir := filepath.Join(paths.SnapshotsDir, projectKey)
		if err := os.MkdirAll(snapDir, 0o755); err != nil {
			return err
		}
		snapName := fmt.Sprintf("%d.md", time.Now().UnixNano())
		if err := os.WriteFile(filepath.Join(snapDir, snapName), prev, 0o644); err != nil {
			return err
		}
	}
	tmp := teamFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(t.Render()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, teamFile)
}

// ListSnapshots returns snapshot file paths for a project sorted newest-first.
func ListSnapshots(paths config.Paths, projectKey string) ([]string, error) {
	snapDir := filepath.Join(paths.SnapshotsDir, projectKey)
	entries, err := os.ReadDir(snapDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			files = append(files, filepath.Join(snapDir, e.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(files)))
	return files, nil
}

// Undo restores the most recent snapshot for a project and removes that snapshot.
func Undo(paths config.Paths, projectKey, teamFile string) (string, error) {
	snaps, err := ListSnapshots(paths, projectKey)
	if err != nil {
		return "", err
	}
	if len(snaps) == 0 {
		return "", fmt.Errorf("no snapshots available for project %s", projectKey)
	}
	latest := snaps[0]
	data, err := os.ReadFile(latest)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(teamFile, data, 0o644); err != nil {
		return "", err
	}
	_ = os.Remove(latest)
	return latest, nil
}

func countLeadingSpaces(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			n++
		} else {
			break
		}
	}
	return n
}

func stripYAMLComment(line string) string {
	inQuotes := false
	var q byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inQuotes {
			if c == q {
				inQuotes = false
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuotes = true
			q = c
			continue
		}
		if c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return line[:i]
		}
	}
	return line
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
