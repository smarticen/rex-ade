package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/tui"
)

// A reused layer receives only a focus and filter request, never simulated keystrokes.
// The last explicit shortcut wins. Binding the request to the Rex block keeps
// it local to that instance even when multiple managers are open.
type navigation struct{ Tab, Scope, Root, Reveal string }

func navigationPath(dir, block string) string {
	if dir == "" || block == "" {
		return ""
	}
	return filepath.Join(dir, "ui", fmt.Sprintf("%x.json", sha256.Sum256([]byte(block))))
}

func (o manageOptions) requestNavigation(block string) error {
	if err := o.validate(); err != nil {
		return err
	}
	path := navigationPath(o.StateDir, block)
	if path == "" {
		return fmt.Errorf("missing manager identity")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return state.Write(path, navigation{o.Tab, o.Scope, o.Root, o.Reveal})
}

func consumeNavigation(path string) (tui.Navigation, bool) {
	if path == "" || os.Rename(path, path+".reading") != nil {
		return tui.Navigation{}, false
	}
	data, err := os.ReadFile(path + ".reading")
	_ = os.Remove(path + ".reading")
	var v navigation
	if err != nil || json.Unmarshal(data, &v) != nil {
		return tui.Navigation{}, false
	}
	o := manageOptions{Tab: v.Tab, Scope: v.Scope, Reveal: v.Reveal}
	if o.validate() != nil {
		return tui.Navigation{}, false
	}
	focus, scope := managerInitialSelection(o)
	if v.Tab == "" && v.Scope == "" && v.Reveal == "" {
		if !filepath.IsAbs(v.Root) {
			return tui.Navigation{}, false
		}
		focus = tui.KeepFocus
	}
	return tui.Navigation{Focus: focus, Scope: scope, Root: v.Root, Reveal: v.Reveal}, true
}
