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

// LayoutConfig controls pane concurrency and worktree defaults for a project's ADE session.
type LayoutConfig struct {
	Mode            string // "sidebar" (default) | "tabs"
	MaxPanes        int    // max concurrent sidebar worker panes (default 3)
	DefaultWorktree bool   // whether new tasks create git worktrees by default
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
	Version int
	Layout  LayoutConfig
	Lead    string
	Members map[string]Member
	Body    string // Markdown collaboration guidelines readable by lead & worker agents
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
