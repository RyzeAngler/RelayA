package chatroom

import (
	"slices"
	"testing"
)

func TestReportedPathsRequireCompleteOwnMemberFile(t *testing.T) {
	const session = "13b223c2-189c-449a-a771-e2384d5bd359"
	dir := "docs/.suxuan/" + session + "/codex/"
	target := dir + "release note.md"
	body := "见 [" + "说明](" + dir + "release%20note.md)\n- " + target + "\n" + dir + "a%20b.md\n[跳出](" + dir + "%2e%2e%2fprivate.md)\n路径 " + dir + "unmarked.md extra\n`/absolute/" + dir + "leak.md`\n`docs/.suxuan/" + session + "/other/secret.md`"
	if got := ReportedPaths(body, session, "codex"); !slices.Equal(got, []string{target, dir + "a%20b.md"}) {
		t.Fatalf("reported paths %v", got)
	}
}
