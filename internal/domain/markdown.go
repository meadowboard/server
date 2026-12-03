package domain

import (
	"slices"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

var markdown = goldmark.New(goldmark.WithExtensions(extension.Table, extension.TaskList))

// NormalizeMarkdown applies the text rule to a Markdown body and strips
// raw HTML: HTML blocks and inline HTML are removed, everything else is
// kept byte for byte. Markdown bodies are CommonMark plus GFM tables and
// task lists (specs/data-model.md).
func NormalizeMarkdown(s string) string {
	src := []byte(NormalizeText(s))
	var cut []text.Segment
	doc := markdown.Parser().Parse(text.NewReader(src))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.HTMLBlock:
			for i := 0; i < n.Lines().Len(); i++ {
				cut = append(cut, n.Lines().At(i))
			}
			if n.HasClosure() {
				cut = append(cut, n.ClosureLine)
			}
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				cut = append(cut, n.Segments.At(i))
			}
		}
		return ast.WalkContinue, nil
	})
	if len(cut) == 0 {
		return string(src)
	}
	slices.SortFunc(cut, func(a, b text.Segment) int { return a.Start - b.Start })
	out := make([]byte, 0, len(src))
	pos := 0
	for _, seg := range cut {
		if seg.Start < pos {
			continue
		}
		out = append(out, src[pos:seg.Start]...)
		pos = seg.Stop
	}
	out = append(out, src[pos:]...)
	// Stripping can leave whitespace at the ends.
	return NormalizeText(string(out))
}
