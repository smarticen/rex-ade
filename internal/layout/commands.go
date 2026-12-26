package layout

import (
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/session"
)

func appendHarnessAccessDirs(argv []string, harness, permission string, paths config.Paths) []string {
	if permission == "collaborate" {
		if paths.StateDir != "" {
			argv = append(argv, "--add-dir", paths.StateDir)
		}
		return argv
	}
	if strings.EqualFold(harness, "agy") && (permission == "readonly" || permission == "auto") {
		if paths.ConfigDir != "" {
			argv = append(argv, "--add-dir", paths.ConfigDir)
		}
		if paths.StateDir != "" && paths.StateDir != paths.ConfigDir {
			argv = append(argv, "--add-dir", paths.StateDir)
		}
	}
	return argv
}

func replacePaneMarker(text, newToken string) string {
	marker := session.FormatMarker(newToken)
	start := strings.Index(text, "[rex-ade-pane:")
	if start >= 0 {
		if end := strings.IndexByte(text[start:], ']'); end >= 0 {
			return text[:start] + marker + text[start+end+1:]
		}
	}
	return strings.TrimRight(text, "\n") + " " + marker
}
