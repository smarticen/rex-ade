package rexade

import (
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedPluginIsActionOnly(t *testing.T) {
	want := []string{"init.lua", "lua/actions.lua", "lua/switcher.lua", "skill/SKILL.md"}
	var got []string
	subscription := regexp.MustCompile(`\brex\s*\.\s*(on|wait|subscribe)\s*[(\x7b'"]|terminal\.program_status_changed`)
	err := fs.WalkDir(Assets, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got = append(got, path)
		if strings.HasSuffix(path, ".lua") {
			data, err := Assets.ReadFile(path)
			if err != nil {
				return err
			}
			if subscription.Match(data) {
				t.Errorf("global event subscription in %s", path)
			}
		}
		return nil
	})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("embedded files %v, want %v, err %v", got, want, err)
	}
}
