package team

import (
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
)

const handwrittenTeam = "\ufeff---\r\n" +
	"# Project notes\r\n" +
	"lead: @lead    # active coordinator\r\n" +
	"layout:\r\n" +
	"  board: true    # left pane\r\n" +
	"  future_option: kept\r\n" +
	"members:\r\n" +
	"  @lead:\r\n" +
	"    harness: codex\r\n" +
	"    model:    'model #1'   # pinned\r\n" +
	"    role: \"Lead \\\"quoted\\\" #3\"  # role\r\n" +
	"    extension:\r\n" +
	"      key: unchanged\r\n" +
	"  api:\r\n" +
	"    harness: claude\r\n" +
	"    role: owner's helper  # worker\r\n" +
	"    readonly: true\r\n" +
	"    permission: full\r\n" +
	"workflow:\r\n" +
	"  - lead -> api: discuss <-> scope  # optional\r\n" +
	"  - from: @lead\r\n" +
	"    to: user\r\n" +
	"    note: 'owner''s #1: review'  # retained\r\n" +
	"x-other:\r\n" +
	"  nested: private\r\n" +
	"# Keep this last comment\r\n" +
	"---\r\n\r\n\r\n## Protocol  \r\n\r\n---\r\n正文 without final newline"

func TestDocumentEditsPreserveHandwrittenSource(t *testing.T) {
	tm, err := Parse(handwrittenTeam)
	if err != nil {
		t.Fatal(err)
	}
	if got := tm.Render(); got != handwrittenTeam {
		t.Fatalf("source changed without an edit:\n%q", got)
	}
	lead := tm.Members["lead"]
	if lead.Role != "Lead \"quoted\" #3" || tm.Members["api"].Role != "owner's helper" || tm.Workflow[0].Label != "discuss <-> scope" || tm.Workflow[0].Bidirectional || tm.Workflow[1].Label != "owner's #1: review" {
		t.Fatalf("incorrect scalar or workflow decoding: %+v", tm)
	}
	lead.Model = "next #2"
	tm.Members["lead"] = lead
	want := strings.Replace(handwrittenTeam, "'model #1'", "\"next #2\"", 1)
	if got := tm.Render(); got != want {
		t.Fatalf("editing one value rewrote unrelated lines:\n%q", got)
	}
	lead.Reasoning = "high"
	tm.Members["lead"] = lead
	tm.Members["qa"] = Member{Name: "qa", Harness: "codex", Role: "质量 #1: owner's notes"}
	delete(tm.Members, "api")
	tm.Workflow = tm.Workflow[1:]
	out := tm.Render()
	for _, keep := range []string{
		"# optional", "# worker", "# Keep this last comment", "  - from: @lead\r\n    to: user\r\n    note: 'owner''s #1: review'  # retained",
		"    extension:\r\n      key: unchanged", "x-other:\r\n  nested: private", "---\r\n\r\n\r\n## Protocol  \r\n\r\n---\r\n正文 without final newline",
	} {
		if !strings.Contains(out, keep) {
			t.Fatalf("missing %q in:\n%s", keep, out)
		}
	}
	again, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := again.Members["api"]; exists || len(again.Workflow) != 1 || again.Members["qa"].Role != tm.Members["qa"].Role || again.Members["lead"].Reasoning != "high" || again.Render() != out {
		t.Fatalf("unstable edited document:\n%s", out)
	}
}

func TestCanonicalDocumentRoundTripsQuotedValuesAndWorkflow(t *testing.T) {
	tm := sampleTeam()
	tm.Version = 0
	on := true
	tm.Layout.Board = &on
	m := tm.Members["coder"]
	m.Role = "  quoted \"role\": #1\tC:\\working\\folder\nsecond line  "
	m.Model = "model: fine #2"
	tm.Members["coder"] = m
	tm.Workflow[0].Label = "escapes \"\\\" and arrow <-> in a label #2"
	tm.Body = "\n  # Heading\n\nno final newline"
	rendered := tm.Render()
	if tm.Version != 0 {
		t.Fatal("Render mutated the team")
	}
	again, err := Parse(rendered)
	if err != nil {
		t.Fatal(err)
	}
	if again.Members["coder"] != m || again.Workflow[0] != tm.Workflow[0] || again.Layout.Board == nil || !*again.Layout.Board || again.Body != tm.Body || again.Render() != rendered {
		t.Fatalf("round trip lost data:\n%q", rendered)
	}
}

func TestMemberPermissionMatchesLaunch(t *testing.T) {
	tm, err := Parse(handwrittenTeam)
	if err != nil {
		t.Fatal(err)
	}
	member := tm.Members["api"]
	if !member.Readonly || member.Permission != "full" {
		t.Fatal("review-only role instruction changed configured permission")
	}
	member.Permission = "collaborate"
	tm.Members["api"] = member
	reg, err := config.LoadHarnessRegistry("", mockLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if issues := tm.Validate(reg); len(issues) != 1 || !strings.Contains(issues[0].Message, "collaborate") {
		t.Fatalf("unlaunchable permission passed validation: %v", issues)
	}
	member.Permission = "full"
	tm.Members["api"] = member
	if issues := tm.Validate(reg); len(issues) != 0 {
		t.Fatalf("review-only role with full permission should be launchable: %v", issues)
	}
}

func TestRejectAmbiguousTeamFields(t *testing.T) {
	for _, front := range []string{
		"lead: x\nlead: y",
		"members:\n  coder:\n    harness: codex\n  @coder:\n    harness: claude",
		"members:\n  coder:\n    harness: codex\n    harness: agy",
		"members:\n  coder:\n    readonly: maybe",
		"layout:\n  board: occasionally",
		"layout:\n  max_panes: 0",
		"layout:\n  board_ratio: invalid",
		"workflow:\n  - from: x\n    mode: invalid",
		"workflow:\n  - from: x\n    from: y",
		"workflow:\n  - from: x\n    typo: y",
	} {
		if _, err := Parse("---\n" + front + "\n---"); err == nil {
			t.Fatalf("expected parse error for %q", front)
		}
	}
}

func TestInsertAbsentSectionsAndRetainExtensions(t *testing.T) {
	tm := mustParse(t, "---\nlead: lead\nmembers: {}  # team\nworkflow: []\nother: keep\n---")
	tm.Layout.BoardRatio = 20
	tm.Members["lead"] = Member{Name: "lead", Harness: "codex"}
	tm.Workflow = []WorkflowStep{{From: "user", To: "lead", Label: "plan"}}
	tm.Body = "New instructions"
	out := tm.Render()
	parsed := mustParse(t, out)
	if !strings.Contains(out, "# team") || !strings.Contains(out, "other: keep") || parsed.Layout.BoardRatio != 20 ||
		parsed.Members["lead"].Harness != "codex" || parsed.Body != tm.Body || len(parsed.Workflow) != 1 || parsed.Workflow[0] != tm.Workflow[0] {
		t.Fatalf("failed to insert sections:\n%s", out)
	}
}

func TestValidateMemberAliases(t *testing.T) {
	tm := sampleTeam()
	tm.Members["σ"] = Member{Name: "σ", Harness: "codex"}
	if issues := tm.Validate(nil); len(issues) > 0 {
		t.Fatalf("valid roster: %v", issues)
	}
	for _, name := range []string{"", "a b", "A->B", "all", "user", "uſer", "Coder", "ς", "Σ"} {
		tm.Members[name] = Member{Name: name, Harness: "codex"}
		if issues := tm.Validate(nil); len(issues) == 0 {
			t.Fatalf("ambiguous alias %q passed validation", name)
		}
		delete(tm.Members, name)
	}
}

func TestAliasKeyAgreesWithDelivery(t *testing.T) {
	labels := []string{"@工程", "@Api", "@API", "@Κ", "@K", "@K", "@k", "@I", "@İ", "@i", "@ſ", "@s", "@S", "@Σ", "@ς", "@σ"}
	for _, a := range labels {
		for _, b := range labels {
			if (AliasKey(a) == AliasKey(b)) != strings.EqualFold(a, b) {
				t.Errorf("alias equivalence mismatch for %q and %q", a, b)
			}
		}
	}
}
