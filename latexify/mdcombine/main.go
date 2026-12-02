// mdcombine reads SUMMARY.md and concatenates every referenced Markdown file
// into a single Markdown document.
//
// Headings in each file are demoted according to the file's position in the
// book, the same way latexify maps them onto chapters and sections: an h1 in a
// top-level (chapter) file becomes an h2, an h1 in a file nested one level
// below becomes an h3, and so on.  The title page is left as-is, so its h1
// remains the document's only h1.
//
// Gaps in a file's heading levels (e.g. "#" followed directly by "###") are
// closed up.  Apart from heading levels and footnote labels (which are
// prefixed with the file name, since every file numbers its footnotes from 1),
// file contents are copied verbatim.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/pflag"

	"github.com/ts4z/barge-rulebook/latexify/mdbook"
)

// Config holds command-line options
type Config struct {
	SourceDir   string
	OutputFile  string
	SummaryFile string
}

// Markdown supports only six heading levels.
const maxHeadingLevel = 6

// Matches sub-appendix titles like "Appendix A.1:", "Appendix D.2:"
var subAppendixPattern = regexp.MustCompile(`^Appendix [A-Z]+\.[0-9]+:`)

// ATX heading: up to three spaces of indentation, 1-6 '#', then a space, tab,
// or end of line.
var atxHeadingPattern = regexp.MustCompile(`^( {0,3})(#{1,6})([ \t].*)?$`)

// Opening or closing code fence.
var fencePattern = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")

// Footnote reference or definition label, e.g. [^1] or [^1]:
var footnotePattern = regexp.MustCompile(`\[\^([^\]\s]+)\]`)

func main() {
	config := parseFlags()

	if err := run(config); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func parseFlags() *Config {
	config := &Config{}

	pflag.StringVar(&config.SourceDir, "source-dir", "src", "Source directory containing markdown files")
	pflag.StringVarP(&config.OutputFile, "output", "o", "COMBINED.md", "Output Markdown file")
	pflag.StringVar(&config.SummaryFile, "summary", "src/SUMMARY.md", "Path to SUMMARY.md file")

	pflag.Parse()

	return config
}

func run(config *Config) error {
	summary, err := mdbook.ParseSummary(config.SummaryFile)
	if err != nil {
		return fmt.Errorf("parsing summary: %w", err)
	}

	var buf bytes.Buffer
	first := true

	var emit func(node *mdbook.SummaryNode, shift int) error
	emit = func(node *mdbook.SummaryNode, shift int) error {
		if node.FilePath != "" {
			if !first {
				buf.WriteString("\n")
			}
			first = false
			if err := appendFile(&buf, config.SourceDir, node.FilePath, shift); err != nil {
				return fmt.Errorf("rendering %s: %w", node.FilePath, err)
			}
		}
		for _, child := range node.Children {
			if err := emit(child, child.Level+1); err != nil {
				return err
			}
		}
		return nil
	}

	for sectionIdx, section := range summary.Sections {
		isAppendix := sectionIdx == len(summary.Sections)-1
		for _, node := range section {
			shift := node.Level + 1
			switch {
			case sectionIdx == 0:
				// Title page keeps its h1.
				shift = 0
			case isAppendix && isSubAppendix(node.Title):
				// Sub-appendices nest under the preceding appendix.
				shift = 2
			}
			if err := emit(node, shift); err != nil {
				return err
			}
		}
	}

	if err := os.WriteFile(config.OutputFile, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}
	fmt.Printf("Successfully generated %s\n", config.OutputFile)
	return nil
}

func isSubAppendix(title string) bool {
	return subAppendixPattern.MatchString(title)
}

// appendFile copies a Markdown file into buf, demoting headings by shift
// levels and making footnote labels unique to the file.
func appendFile(buf *bytes.Buffer, sourceDir, basePath string, shift int) error {
	mdPath := filepath.Join(sourceDir, basePath+".md")
	content, err := os.ReadFile(mdPath)
	if err != nil {
		return fmt.Errorf("reading markdown file: %w", err)
	}

	footnotePrefix := filepath.Base(basePath) + "-"

	// Fence currently open, e.g. "```" or "~~~~"; empty outside code blocks.
	fence := ""

	var headings headingNormalizer

	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 0, 64*1024), len(content)+1)
	lineNo := 0
	for scanner.Scan() {
		line := scanner.Text()
		lineNo++

		if m := fencePattern.FindStringSubmatch(line); m != nil {
			marker := m[1]
			if fence == "" {
				fence = marker
			} else if marker[0] == fence[0] && len(marker) >= len(fence) &&
				strings.TrimSpace(line[strings.Index(line, marker)+len(marker):]) == "" {
				fence = ""
			}
			buf.WriteString(line)
			buf.WriteByte('\n')
			continue
		}
		if fence != "" {
			buf.WriteString(line)
			buf.WriteByte('\n')
			continue
		}

		if m := atxHeadingPattern.FindStringSubmatch(line); m != nil {
			level := headings.normalize(len(m[2])) + shift
			if level > maxHeadingLevel {
				fmt.Fprintf(os.Stderr, "warning: %s:%d: heading level %d exceeds %d, clamping\n",
					mdPath, lineNo, level, maxHeadingLevel)
				level = maxHeadingLevel
			}
			line = m[1] + strings.Repeat("#", level) + m[3]
		}

		buf.WriteString(rewriteFootnotes(line, footnotePrefix))
		buf.WriteByte('\n')
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", mdPath, err)
	}
	if fence != "" {
		fmt.Fprintf(os.Stderr, "warning: %s: unterminated code fence\n", mdPath)
	}
	return nil
}

// headingNormalizer closes gaps in a file's heading levels, so that a heading
// is never more than one level below its parent (e.g. "# A" followed by
// "### B" yields levels 1 and 2).
type headingNormalizer struct {
	// Enclosing headings, outermost first.
	stack []struct{ orig, level int }
}

func (h *headingNormalizer) normalize(orig int) int {
	for len(h.stack) > 0 && h.stack[len(h.stack)-1].orig >= orig {
		h.stack = h.stack[:len(h.stack)-1]
	}
	level := 1
	if len(h.stack) > 0 {
		level = h.stack[len(h.stack)-1].level + 1
	}
	h.stack = append(h.stack, struct{ orig, level int }{orig, level})
	return level
}

// rewriteFootnotes prefixes footnote labels outside of inline code spans.
func rewriteFootnotes(line, prefix string) string {
	if !strings.Contains(line, "[^") {
		return line
	}
	var out strings.Builder
	for len(line) > 0 {
		tick := strings.IndexByte(line, '`')
		if tick < 0 {
			out.WriteString(footnotePattern.ReplaceAllString(line, "[^"+prefix+"$1]"))
			break
		}
		out.WriteString(footnotePattern.ReplaceAllString(line[:tick], "[^"+prefix+"$1]"))
		line = line[tick:]

		// Copy the code span through its matching run of backticks.
		run := len(line) - len(strings.TrimLeft(line, "`"))
		closing := strings.Index(line[run:], line[:run])
		if closing < 0 {
			out.WriteString(line)
			break
		}
		end := run + closing + run
		out.WriteString(line[:end])
		line = line[end:]
	}
	return out.String()
}
