package chatroom

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

var reportMarkup = regexp.MustCompile("\x60([^\x60\r\n]+)\x60|\\]\\((?:<([^>\r\n]+)>|([^()\r\n]+))\\)")

// ReportedPaths recognizes complete member paths in final-answer code spans,
// Markdown link destinations, or a line containing just the path.
func ReportedPaths(body, session, member string) []string {
	if !IsFileSession(session) || !safeReportSegment(member) {
		return nil
	}
	prefix := "docs/.suxuan/" + session + "/" + member + "/"
	seen := make(map[string]bool)
	var paths []string
	add := func(name string) {
		if !strings.HasPrefix(name, prefix) || !safeReportSegment(strings.TrimPrefix(name, prefix)) || seen[name] {
			return
		}
		seen[name] = true
		paths = append(paths, name)
	}
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		add(strings.TrimSpace(strings.TrimPrefix(line, "- ")))
		for _, m := range reportMarkup.FindAllStringSubmatch(line, -1) {
			if m[1] != "" {
				add(m[1])
				continue
			}
			target := m[2]
			if target == "" {
				target = m[3]
			}
			if decoded, err := url.PathUnescape(target); err == nil {
				add(decoded)
			}
		}
	}
	return paths
}

func safeReportSegment(value string) bool {
	return value != "" && len(value) <= 255 && !strings.HasPrefix(value, ".") &&
		!strings.ContainsAny(value, "/\\:") && strings.IndexFunc(value, unicode.IsControl) < 0
}

func ReportedFormat(filename string) string {
	switch strings.ToLower(path.Ext(filename)) {
	case ".md":
		return "stage-markdown"
	case ".json":
		return "json"
	default:
		return ""
	}
}
