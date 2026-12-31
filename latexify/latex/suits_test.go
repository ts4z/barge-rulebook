package latex

import (
	"bytes"
	"testing"
)

func TestSuitVariationSelectorsStripped(t *testing.T) {
	const suits = "♠♥♦♣"
	for _, selector := range []string{"", "\uFE0E", "\uFE0F", "&#xFE0E;", "&#xFE0F;"} {
		var md string
		for _, suit := range suits {
			md += string(suit) + selector
		}
		result, err := RenderMarkdownToLatex([]byte(md+"\n"), 0, "")
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		NewSectionAwareWriter(&buf, 0).WriteText(result.Body)
		if got, want := buf.String(), suits+"\n\n"; got != want {
			t.Errorf("body with selector %+q: got %+q, want %+q", selector, got, want)
		}
	}

	var buf bytes.Buffer
	NewSectionAwareWriter(&buf, 0).WriteChapter("A♠\uFE0F K♥\uFE0E")
	if got, want := buf.String(), "\\chapter{A♠ K♥}\n"; got != want {
		t.Errorf("chapter: got %+q, want %+q", got, want)
	}
}
