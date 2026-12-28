// Package htmlsegments splits HTML that Coolify stores, for example validation errors, into the text segments that the
// Svelte pages render. It ports App\Support\HtmlSegments.
package htmlsegments

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/inertia"
	"app/internal/phpvalue"
	"golang.org/x/net/html"
)

var (
	blocks  = []string{"div", "p", "pre"}
	dropped = []string{"script", "style", "template", "noscript", "iframe", "object", "embed", "svg", "math"}
	webLink = regexp.MustCompile(`(?i)^https?://`)
)

// Of is HtmlSegments::fromHtml().
func Of(text string) []inertia.Props {
	if text == "" {
		return []inertia.Props{}
	}
	document, err := html.ParseWithOptions(strings.NewReader("<!DOCTYPE html><html><body>"+text+"</body></html>"), html.ParseOptionEnableScripting(false))
	if err != nil {
		return []inertia.Props{}
	}
	for node := range document.Descendants() {
		if node.Type == html.ElementNode && node.Data == "body" {
			return children(node)
		}
	}
	return []inertia.Props{}
}

func children(parent *html.Node) []inertia.Props {
	out := []inertia.Props{}
	for node := range parent.ChildNodes() {
		for _, segment := range segments(node) {
			last := len(out) - 1
			if segment.Get("type") == "text" && last >= 0 && out[last].Get("type") == "text" {
				out[last] = plain(out[last].Get("text").(string) + segment.Get("text").(string))
				continue
			}
			out = append(out, segment)
		}
	}
	return out
}

func plain(text string) inertia.Props { return inertia.P("type", "text", "text", text) }

func segments(node *html.Node) []inertia.Props {
	if node.Type == html.TextNode {
		if node.Data == "" {
			return nil
		}
		return []inertia.Props{plain(node.Data)}
	}
	if node.Type != html.ElementNode {
		return nil
	}
	tag := strings.ToLower(node.Data)
	switch {
	case slices.Contains(dropped, tag):
		return nil
	case tag == "br":
		return []inertia.Props{inertia.P("type", "break")}
	case tag == "a":
		address, text := phpvalue.Trim(attribute(node, "href")), content(node)
		if !webLink.MatchString(address) {
			if text == "" {
				return nil
			}
			return []inertia.Props{plain(text)}
		}
		return []inertia.Props{inertia.P("type", "link", "text", text, "href", address, "contrast", hasClass(node, "text-black"))}
	case slices.Contains(blocks, tag):
		return []inertia.Props{inertia.P("type", "block", "tag", tag, "error", hasClass(node, "text-error"), "children", children(node))}
	}
	return children(node)
}

func attribute(node *html.Node, name string) string {
	for _, a := range node.Attr {
		if a.Key == name && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

func hasClass(node *html.Node, class string) bool {
	return slices.Contains(strings.Fields(attribute(node, "class")), class)
}

func content(node *html.Node) string {
	var out strings.Builder
	for child := range node.Descendants() {
		if child.Type == html.TextNode {
			out.WriteString(child.Data)
		}
	}
	return out.String()
}
