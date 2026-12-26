package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

type failedSubmission struct{ *rex.MockClient }

func (failedSubmission) SendText(string, string, bool) error { return errors.New("lost response") }

func TestDeliveryReportsQueuedMessageBeforeFatal(t *testing.T) {
	// Run the real command handler in a child because fatal calls os.Exit.
	const child = "REX_ADE_TEST_MESSAGE_COMMAND"
	if command := os.Getenv(child); command != "" {
		t.Setenv("REX_BLOCK", "lead")
		client := rex.NewMockClient()
		for _, id := range []string{"lead", "worker"} {
			client.Blocks[id] = rex.Block{ID: id, Label: "@" + id, SessionID: "s", WindowID: "w", ProgramStatus: rex.StatusIdle}
		}
		m := &mailbox.Manager{Client: failedSubmission{client}, Paths: config.Paths{StateDir: "."}}
		if command == "send" {
			cmdSend(m, []string{"@worker", "second", "--wait", "0"})
		} else {
			cmdReply(m, []string{"request", "second", "--wait", "0"})
		}
		return
	}

	for _, command := range []string{"send", "reply"} {
		t.Run(command, func(t *testing.T) {
			root := t.TempDir()
			if err := state.Update(root, func(reg *state.Registry) error {
				for _, id := range []string{"lead", "worker"} {
					reg.Agents[id] = &state.Agent{Block: id, Alias: "@" + id, Session: "s", Window: "w"}
				}
				reg.Messages = []state.Message{
					{ID: "request", FromBlock: "worker", ToBlock: "lead", Status: "submitted"},
					{ID: "first", ToBlock: "worker", Body: "first", Status: "queued"},
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestDeliveryReportsQueuedMessageBeforeFatal$")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), child+"="+command)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), "message first uncertain") {
				t.Fatalf("expected first message failure: %v, %s", err, stderr.String())
			}
			reg, err := state.Snapshot(root)
			if err != nil || len(reg.Messages) != 3 || reg.Messages[2].Status != "queued" {
				t.Fatalf("second message missing: %v, %+v", err, reg)
			}
			id := reg.Messages[2].ID
			want := "msg=" + id + " status=queued\n"
			if command == "reply" {
				want = "reply=" + id + " -> @worker (queued)\n"
			}
			if string(out) != want {
				t.Fatalf("stdout %q, want %q", out, want)
			}
		})
	}
}
