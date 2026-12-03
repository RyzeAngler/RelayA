package gitinspect

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiffTruncationPreservesUTF8AtEveryRuneByteBoundary(t *testing.T) {
	text := "a中🙂z"
	for limit := 0; limit <= len(text)+1; limit++ {
		got := truncateUTF8(text, limit)
		if !utf8.ValidString(got) || len(got) > limit || !strings.HasPrefix(text, got) {
			t.Fatalf("invalid bounded UTF-8 at limit %d: %q", limit, got)
		}
	}
	output := &limitedDiff{limit: 4}
	_, _ = output.Write([]byte("a中")[:2])
	_, _ = output.Write([]byte("a中")[2:])
	if got := truncateUTF8(output.String(), output.Len()); got != "a中" {
		t.Fatalf("a rune split across writes was lost: %q", got)
	}
}
