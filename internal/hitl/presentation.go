package hitl

import (
	"fmt"
	"strings"
)

// DiffLineType classifies a single diff line as added, removed, or context.
type DiffLineType string

const (
	DiffLineAdded   DiffLineType = "added"
	DiffLineRemoved DiffLineType = "removed"
	DiffLineContext DiffLineType = "context"
)

// DiffLine represents one line in a code diff display. OldLine/NewLine are
// 1-based line numbers in the original/new file respectively (0 when N/A).
type DiffLine struct {
	Type    DiffLineType `json:"type"`
	Content string       `json:"content"`
	OldLine int          `json:"old_line,omitempty"`
	NewLine int          `json:"new_line,omitempty"`
}

// ApprovalPresentation is a safe, human-readable view of an exact approval
// binding. ToolArgs remains authoritative; this structure is display-only.
type ApprovalPresentation struct {
	Title   string         `json:"title"`
	Summary string         `json:"summary,omitempty"`
	Items   []ApprovalItem `json:"items,omitempty"`
	Risk    string         `json:"risk,omitempty"`
}

type ApprovalItem struct {
	Action string     `json:"action"`
	Target string     `json:"target,omitempty"`
	Detail string     `json:"detail,omitempty"`
	Diff   []DiffLine `json:"diff,omitempty"`
}

// PlainText keeps older clients readable without exposing raw arguments.
// Diff content is intentionally omitted from the plain-text fallback.
func (p ApprovalPresentation) PlainText() string {
	var lines []string
	if p.Title != "" {
		lines = append(lines, p.Title)
	}
	if p.Summary != "" {
		lines = append(lines, p.Summary)
	}
	for i, item := range p.Items {
		line := fmt.Sprintf("%d. %s", i+1, item.Action)
		if item.Target != "" {
			line += ": " + item.Target
		}
		if item.Detail != "" {
			line += "（" + item.Detail + "）"
		}
		lines = append(lines, line)
	}
	if p.Risk != "" {
		lines = append(lines, "注意："+p.Risk)
	}
	return strings.Join(lines, "\n")
}
