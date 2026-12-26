package rex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

var sendSubmitDelay = 350 * time.Millisecond

type blockPastePayload struct {
	Text string `json:"text"`
}

type blockPasteEvent struct {
	Type    string            `json:"type"`
	Payload blockPastePayload `json:"payload"`
}

type blockEventRequest struct {
	BlockID string          `json:"block_id"`
	Event   blockPasteEvent `json:"event"`
}

func (client *CLIClient) pasteText(id, body string) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(blockEventRequest{
		BlockID: id,
		Event: blockPasteEvent{
			Type:    "paste",
			Payload: blockPastePayload{Text: body},
		},
	}); err != nil {
		return err
	}
	_, err := client.run(strings.TrimSuffix(buf.String(), "\n"), "api", "call", "-s", id, "block.event", "-")
	return err
}

func (client *CLIClient) paste(id, body string) error {
	if !validID(id) {
		return fmt.Errorf("explicit block required")
	}
	if !validText(body) {
		return fmt.Errorf("paste requires UTF-8 text without NUL bytes")
	}
	if err := client.pasteText(id, body); err != nil {
		// A transport failure may mean the paste already arrived. Only retry
		// when Rex explicitly rejected the method as unsupported.
		switch rejection(err) {
		case "unknown command api", "unknown command api for rex",
			"unknown command call for rex api", "unrecognized subcommand api",
			"unknown api method block.event", "unknown method block.event",
			"unsupported api method block.event", "unsupported method block.event",
			"method not found block.event", "method block.event not found":
			_, err := client.run(body, "send", "-b", id)
			return err
		default:
			return err
		}
	}
	return nil
}

func (client *CLIClient) SendText(id, body string, submit bool) error {
	if !submit {
		return client.paste(id, body)
	}
	_, err := client.SubmitText(id, body)
	return err
}

// SubmitText timestamps the start of Enter, after the paste settling delay.
// A fast TUI can report done before the rex send-key process even exits.
func (client *CLIClient) SubmitText(id, body string) (time.Time, error) {
	if err := client.paste(id, body); err != nil {
		return time.Time{}, err
	}
	if sendSubmitDelay > 0 {
		timer := time.NewTimer(sendSubmitDelay)
		defer timer.Stop()
		ctx := client.context()
		select {
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		case <-timer.C:
		}
	}
	submitted := time.Now().UTC()
	_, err := client.run("", "send-key", "-b", id, "enter")
	return submitted, err
}

func (client *CLIClient) CaptureBlock(id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("explicit block required")
	}
	raw, err := client.run("", "capture", "-b", id)
	return string(raw), err
}
