package domain

import (
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Mentions returns the ids of the actors a Markdown body mentions, in
// order of first appearance and without repeats. A mention is a link whose
// target is "mention:" followed by an actor id (specs/notifications.md,
// Mentions). The link text is ignored, and so are mentions inside code.
func Mentions(md string) []string {
	src := []byte(md)
	var ids []string
	doc := markdown.Parser().Parse(text.NewReader(src))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := n.(*ast.Link)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}
		target, ok := strings.CutPrefix(string(link.Destination), "mention:")
		if !ok {
			return ast.WalkContinue, nil
		}
		id, err := uuid.Parse(target)
		if err != nil || len(target) != 36 {
			return ast.WalkContinue, nil
		}
		if s := id.String(); !slices.Contains(ids, s) {
			ids = append(ids, s)
		}
		return ast.WalkContinue, nil
	})
	return ids
}

// NewMentions returns the mentions in after that are not in before.
func NewMentions(before, after string) []string {
	old := Mentions(before)
	var added []string
	for _, id := range Mentions(after) {
		if !slices.Contains(old, id) {
			added = append(added, id)
		}
	}
	return added
}
