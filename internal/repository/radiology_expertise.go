package repository

import (
	"strings"

	"golang.org/x/net/html"
)

// radiologyExpertiseText preserves visible text and section breaks in a PACS report.
func radiologyExpertiseText(value string) string {
	tokens := html.NewTokenizer(strings.NewReader(value))
	var text strings.Builder
	var ignoredTag string

	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		switch kind {
		case html.TextToken:
			if ignoredTag == "" {
				text.Write(tokens.Text())
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := tokens.TagName()
			tag := string(name)
			if ignoredTag != "" {
				if kind == html.EndTagToken && tag == ignoredTag {
					ignoredTag = ""
				}
				continue
			}
			switch tag {
			case "script", "style", "head", "template":
				if kind == html.StartTagToken {
					ignoredTag = tag
				}
			case "br", "p", "div", "li", "ul", "ol", "blockquote", "pre",
				"h1", "h2", "h3", "h4", "h5", "h6", "table", "tr", "hr":
				text.WriteByte('\n')
			case "td", "th":
				if kind == html.EndTagToken {
					text.WriteByte('\t')
				}
			}
		}
	}

	normalized := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(text.String())
	lines := strings.Split(normalized, "\n")
	nonempty := lines[:0]
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			nonempty = append(nonempty, line)
		}
	}
	return strings.Join(nonempty, "\n")
}
