// Package questions reads what a feature's notes leave open for the user, from
// the decisions.md in its notes folder.
package questions

import (
	"os"
	"path/filepath"
	"strings"
)

// File is the notes file the questions are read from.
const File = "decisions.md"

// sectionHeading starts the list of questions for the user. Every bullet under
// it counts, up to the next heading.
const sectionHeading = "## Open questions for the user"

// openPrefix marks an open item anywhere else in the file.
const openPrefix = "- **Open ("

// Question is one open item: its text on one line, without markdown marks, and
// the line it starts on (counted from 1).
type Question struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Read returns the open questions of the decisions.md in dir. A missing file
// is an error that errors.Is(err, fs.ErrNotExist) reports.
func Read(dir string) ([]Question, error) {
	data, err := os.ReadFile(filepath.Join(dir, File))
	if err != nil {
		return nil, err
	}

	return Parse(string(data)), nil
}

// Parse returns the open questions of a decisions.md: every bullet under "##
// Open questions for the user", then every "- **Open (" bullet elsewhere, in
// file order. A bullet's indented lines below it belong to it. Closed items are
// left out: "- (Closed by R83: …)" and struck-out ones ("- ~~R22~~ closed …").
//
// For example, under the heading, "- R14: ask Tali whether pending leave\n
// should count" gives one question "R14: ask Tali whether pending leave should
// count".
func Parse(text string) []Question {
	var inSection, outside []Question
	section := false
	var current *[]Question

	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#"):
			section = strings.TrimSpace(line) == sectionHeading
			current = nil
		case trimmed == "":
			current = nil
		case strings.HasPrefix(line, "- "):
			current = nil
			if section {
				inSection = append(inSection, Question{Line: i + 1, Text: line[2:]})
				current = &inSection
			} else if strings.HasPrefix(line, openPrefix) {
				outside = append(outside, Question{Line: i + 1, Text: line[2:]})
				current = &outside
			}
		case current != nil:
			last := &(*current)[len(*current)-1]
			last.Text += " " + trimmed
		}
	}

	return openOnly(append(inSection, outside...))
}

// openOnly cleans each question's text and drops the closed ones.
func openOnly(all []Question) []Question {
	var out []Question
	for _, question := range all {
		if isClosed(question.Text) {
			continue
		}
		question.Text = cleanText(question.Text)
		out = append(out, question)
	}

	return out
}

// isClosed reports a bullet the notes marked as done: it starts with
// "(Closed", or with a struck-out name ("~~R22~~ closed 2026-12-08").
func isClosed(text string) bool {
	return strings.HasPrefix(text, "(Closed") || strings.HasPrefix(text, "~~")
}

// cleanText removes bold and strike-through marks and extra spaces.
func cleanText(text string) string {
	text = strings.ReplaceAll(text, "**", "")
	text = strings.ReplaceAll(text, "~~", "")

	return strings.Join(strings.Fields(text), " ")
}
