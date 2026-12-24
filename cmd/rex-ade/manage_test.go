package main

import (
	"flag"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"testing"
)

func TestInterleavedOptions(testingContext *testing.T) {
	flags := flag.NewFlagSet("send", flag.ContinueOnError)
	expect := flags.Bool("expect-reply", false, "")
	reason := flags.String("reasoning", "", "")
	worktree := flags.Bool("worktree", false, "")
	parseFlags(flags, []string{"@dev", "hello", "--expect-reply", "--reasoning", "xhigh", "--worktree", "--", "--literal"})
	if !*expect || !*worktree || *reason != "xhigh" || flags.NArg() != 3 || flags.Arg(2) != "--literal" {
		testingContext.Fatal(flags.Args())
	}
}
func TestRejectUnmanagedWindow(testingContext *testing.T) {
	root := testingContext.TempDir()
	client := rex.NewMockClient()
	session, _ := client.CreateSession("user", root)
	window, _, _ := client.CreateWindow(session.ID, "task:user", root, nil, nil)
	scheduler := layout.Scheduler{Client: client, Paths: config.NewPaths(root, root)}
	if closeTask(&scheduler, window.ID) == nil || len(client.Blocks) != 1 {
		testingContext.Fatal("ordinary window closed")
	}
}
