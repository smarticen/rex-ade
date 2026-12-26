package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func resolveDeliveryMode(steer, queue bool) (string, error) {
	if steer && queue {
		return "", fmt.Errorf("cannot use --steer and --queue together")
	}
	if steer {
		return "steer", nil
	}
	if queue {
		return "queue", nil
	}
	return "", nil
}

func cmdSend(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	messageID := fs.String("id", "", "idempotency key")
	expectReply := fs.Bool("expect-reply", false, "include reply command hint for receiver")
	sessionID := fs.String("session", "", "Rex session ID")
	windowID := fs.String("window", "", "Rex window ID")
	mode := deliveryFlags(mb, fs, args)
	if fs.NArg() < 2 {
		fatal(fmt.Errorf("usage: rex-ade send @<alias> \"<message>\" [--expect-reply] [--steer|--queue] [--wait 90s]"))
	}
	alias := fs.Arg(0)
	body := strings.Join(fs.Args()[1:], " ")

	fromBlock := os.Getenv("REX_BLOCK")
	fromAlias := os.Getenv("REX_ADE_ROLE")
	if fromAlias != "" && !strings.HasPrefix(fromAlias, "@") {
		fromAlias = "@" + fromAlias
	}

	sid, wid := *sessionID, *windowID
	if (sid == "" || wid == "") && fromBlock != "" {
		if cur, err := mb.Client.GetBlock(fromBlock); err == nil {
			if sid == "" {
				sid = cur.SessionID
			}
			if wid == "" {
				wid = cur.WindowID
			}
		}
	}

	target, err := mb.ResolveAlias(sid, wid, alias)
	if err != nil {
		fatal(err)
	}
	res, err := mb.Send(mailbox.Message{
		ID: *messageID, FromBlock: fromBlock,
		FromAlias:   fromAlias,
		ToBlock:     target.ID,
		ToAlias:     target.Label,
		Body:        body,
		Mode:        mode,
		ExpectReply: *expectReply,
	})
	printDelivery(res)
	if err != nil {
		fatal(err)
	}
}

func cmdReply(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("reply", flag.ExitOnError)
	mode := deliveryFlags(mb, fs, args)
	if fs.NArg() < 2 {
		fatal(fmt.Errorf("usage: rex-ade reply <msg_id> \"<message>\" [--steer|--queue] [--wait 90s]"))
	}
	msgID := fs.Arg(0)
	body := strings.Join(fs.Args()[1:], " ")
	fromBlock := os.Getenv("REX_BLOCK")
	fromAlias := os.Getenv("REX_ADE_ROLE")
	if fromAlias != "" && !strings.HasPrefix(fromAlias, "@") {
		fromAlias = "@" + fromAlias
	}
	res, err := mb.ReplyWithMode(msgID, fromBlock, fromAlias, body, mode)
	printDelivery(res)
	if err != nil {
		fatal(err)
	}
}

// A previous queue head may have failed after this message was persisted.
// Show the saved ID and outcome before reporting that error.
func printDelivery(res mailbox.DeliveryResult) {
	if res.Message.ID == "" {
		return
	}
	if c := tty(os.Stdout); c != nil {
		c.delivery(res)
		return
	}
	extra := ""
	if res.Steered {
		extra = " (steered)"
	}
	id, status := terminal.Clean(res.Message.ID), terminal.Clean(res.Reason)
	if res.Message.InReplyTo != "" {
		fmt.Printf("reply=%s -> %s (%s)%s\n", id, terminal.Clean(res.Message.ToAlias), status, extra)
	} else {
		fmt.Printf("msg=%s status=%s%s\n", id, status, extra)
	}
}

func cmdWatch(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	interval := fs.Duration("interval", time.Second, "time between queue checks")
	parseFlags(fs, args)
	duration := 10 * time.Minute
	if fs.NArg() == 1 {
		var err error
		duration, err = time.ParseDuration(fs.Arg(0))
		if err != nil {
			fatal(err)
		}
	}
	if fs.NArg() > 1 || duration <= 0 || *interval <= 0 {
		fatal(fmt.Errorf("usage: rex-ade watch [10m] [--interval 1s]"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	if c := tty(os.Stdout); c != nil {
		c.notice(terminal.Info, "Watching", duration.String()+" · Ctrl-C to stop")
	}
	if err := mb.Watch(ctx, *interval); err != nil {
		fatal(err)
	}
}

func cmdFlush(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("flush", flag.ExitOnError)
	blockID := fs.String("block", "", "target Rex block ID to flush")
	parseFlags(fs, args)
	if fs.NArg() > 0 {
		fatal(fmt.Errorf("unexpected %s argument %q", fs.Name(), fs.Arg(0)))
	}
	if *blockID == "" {
		*blockID = os.Getenv("REX_BLOCK")
	}
	if *blockID == "" {
		fatal(fmt.Errorf("usage: rex-ade flush --block <block_id>"))
	}
	n, err := mb.Flush(*blockID)
	if err != nil {
		fatal(err)
	}
	if n > 0 {
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Submitted", *blockID)
			return
		}
		fmt.Printf("flushed %d message(s) to %s\n", n, *blockID)
	} else if c := tty(os.Stdout); c != nil {
		c.notice(terminal.Muted, "No submission", *blockID)
	}
}

func cmdSay(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("say", flag.ExitOnError)
	mode := deliveryFlags(mb, fs, args)
	results, err := mb.Broadcast(os.Getenv("REX_BLOCK"), strings.Join(fs.Args(), " "), mode)
	c := tty(os.Stdout)
	for _, result := range results {
		if c != nil {
			c.delivery(mailbox.DeliveryResult{Message: result})
			continue
		}
		fmt.Printf("%s msg=%s status=%s\n", terminal.Clean(result.ToAlias), result.ID, result.Status)
	}
	if err != nil {
		fatal(err)
	}
}

func deliveryFlags(mb *mailbox.Manager, fs *flag.FlagSet, args []string) string {
	steer := fs.Bool("steer", false, "allow steering while working")
	queue := fs.Bool("queue", false, "wait until idle or done")
	fs.DurationVar(&mb.Wait, "wait", mailbox.DefaultWait, "retry budget, 0 to return after one attempt")
	parseFlags(fs, args)
	if mb.Wait < 0 {
		fatal(fmt.Errorf("--wait must be non-negative"))
	}
	mode, err := resolveDeliveryMode(*steer, *queue)
	if err != nil {
		fatal(err)
	}
	return mode
}
