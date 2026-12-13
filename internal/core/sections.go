package core

import (
	"regexp"
	"slices"
	"strings"
)

// sectionHeadingRe matches level-2 markdown headings ("## Problem"). Deeper
// headings are content, not structure — "### Option A" inside a design section
// must not count as a required section.
var sectionHeadingRe = regexp.MustCompile(`(?m)^##[ \t]+(\S.*?)[ \t]*$`)

var fenceRe = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")

// sectionHeading is the position of one heading line in a body.
type sectionHeading struct {
	name       string
	start, end int
}

// sectionHeadings finds the level-2 headings of a body. A "## " line inside a
// fenced code block is a comment in somebody's script, not a section. A fence
// that is never closed is ignored, so it cannot hide the rest of the document.
func sectionHeadings(body string) []sectionHeading {
	var all, confirmed []sectionHeading
	fence := ""
	for pos := 0; pos < len(body); {
		next := len(body)
		if i := strings.IndexByte(body[pos:], '\n'); i >= 0 {
			next = pos + i + 1
		}
		line := strings.TrimRight(body[pos:next], "\r\n")

		if m := fenceRe.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "" && !(m[1][0] == '`' && strings.Contains(m[2], "`")):
				fence = m[1]
				confirmed = slices.Clone(all)
			case fence != "" && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "":
				fence = ""
				all = confirmed // drop what was found inside the block
			}
		} else if m := sectionHeadingRe.FindStringSubmatch(line); m != nil {
			all = append(all, sectionHeading{name: strings.TrimSpace(m[1]), start: pos, end: pos + len(line)})
		}
		pos = next
	}
	return all
}

// ParseSections extracts the level-2 section headings from a markdown body,
// in document order, with duplicates removed.
func ParseSections(body string) []string {
	headings := sectionHeadings(body)
	if len(headings) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(headings))
	sections := make([]string, 0, len(headings))
	for _, h := range headings {
		name := h.name
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		sections = append(sections, name)
	}
	return sections
}

// MissingSections returns the required headings that do not appear in the
// description. Comparison is case-insensitive; order follows required.
func MissingSections(description string, required []string) []string {
	if len(required) == 0 {
		return nil
	}
	present := make(map[string]bool)
	for _, s := range ParseSections(description) {
		present[strings.ToLower(s)] = true
	}
	var missing []string
	for _, r := range required {
		if !present[strings.ToLower(r)] {
			missing = append(missing, r)
		}
	}
	return missing
}

// sectionBounds locates the named section in body. It returns the index where
// the section's content starts, the index where it ends (start of the next
// level-2 heading, or len(body)), and whether the section was found.
func sectionBounds(body, heading string) (start, end int, found bool) {
	headings := sectionHeadings(body)
	target := strings.ToLower(strings.TrimSpace(heading))

	for i, h := range headings {
		if strings.ToLower(h.name) != target {
			continue
		}
		start = h.end // just past the heading line
		end = len(body)
		if i+1 < len(headings) {
			end = headings[i+1].start
		}
		return start, end, true
	}
	return 0, 0, false
}

// SectionContent returns the trimmed body of the named section, or an empty
// string when the section is absent or holds nothing.
func SectionContent(body, heading string) string {
	start, end, found := sectionBounds(body, heading)
	if !found {
		return ""
	}
	return strings.TrimSpace(body[start:end])
}

// HasSectionContent reports whether the named section exists and holds
// something other than whitespace.
func HasSectionContent(body, heading string) bool {
	return SectionContent(body, heading) != ""
}

// UpsertSection replaces the body of the named section with content, appending
// the section when it does not exist yet. The rest of the document is left
// byte-for-byte intact.
func UpsertSection(body, heading, content string) string {
	content = strings.TrimSpace(content)
	// The heading is already there; content that repeats it would create an empty
	// section followed by a second one of the same name.
	if h := sectionHeadings(content); len(h) > 0 && h[0].start == 0 && strings.EqualFold(h[0].name, strings.TrimSpace(heading)) {
		content = strings.TrimSpace(content[h[0].end:])
	}

	start, end, found := sectionBounds(body, heading)
	if !found {
		var b strings.Builder
		b.WriteString(strings.TrimRight(body, "\n"))
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString("## " + heading + "\n")
		if content != "" {
			b.WriteString("\n" + content + "\n")
		}
		return b.String()
	}

	replacement := "\n"
	if content != "" {
		replacement = "\n\n" + content + "\n"
	}
	// Keep the blank line that separated this section from the next one.
	if end < len(body) {
		replacement += "\n"
	}
	return body[:start] + replacement + body[end:]
}

// AppendToSection adds content to the end of the named section, preserving
// what is already there. Used to accumulate findings across review rounds.
func AppendToSection(body, heading, content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return body
	}
	existing := SectionContent(body, heading)
	if existing == "" {
		return UpsertSection(body, heading, content)
	}
	return UpsertSection(body, heading, existing+"\n"+content)
}
