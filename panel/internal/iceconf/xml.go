// Package iceconf reads and edits icecast.xml. Comments, unknown elements and
// layout are preserved as far as possible.
package iceconf

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// MaxSize is the largest icecast.xml we accept.
const MaxSize = 2 << 20

var ErrInvalidXML = errors.New("not a valid icecast configuration")

// Config is a parsed icecast.xml.
type Config struct {
	doc  *etree.Document
	root *etree.Element
}

// Parse validates and parses a configuration. DOCTYPE and entity declarations
// are refused, because libxml2 on the Icecast side might resolve them.
func Parse(data []byte) (*Config, error) {
	if len(data) == 0 || len(data) > MaxSize {
		return nil, ErrInvalidXML
	}
	if err := checkTokens(data); err != nil {
		return nil, err
	}
	doc := etree.NewDocument()
	doc.ReadSettings.PreserveCData = true
	if err := doc.ReadFromBytes(data); err != nil {
		return nil, ErrInvalidXML
	}
	root := doc.Root()
	if root == nil || root.Tag != "icecast" || root.Space != "" {
		return nil, ErrInvalidXML
	}
	return &Config{doc: doc, root: root}, nil
}

var declaredEncoding = regexp.MustCompile(`encoding\s*=\s*["']([^"']*)`)

func checkTokens(data []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	depth, roots := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ErrInvalidXML
		}
		switch tok := tok.(type) {
		case xml.ProcInst:
			// Go overlooks a declaration such as encoding = "UTF-7" (with spaces),
			// libxml2 obeys it and would read other tags than we do.
			if m := declaredEncoding.FindSubmatch(tok.Inst); m != nil && !strings.EqualFold(string(m[1]), "utf-8") {
				return ErrInvalidXML
			}
		case xml.Directive:
			return ErrInvalidXML
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			// Icecast's own limit is libxml2's 256 levels; real files use 5.
			if depth++; depth > 32 {
				return ErrInvalidXML
			}
		case xml.EndElement:
			depth--
		}
	}
	if roots != 1 {
		return ErrInvalidXML
	}
	return nil
}

func (c *Config) Bytes() ([]byte, error) { return c.doc.WriteToBytes() }

func isTrue(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "true" || s == "yes" || s == "on" {
		return true
	}
	n, err := strconv.Atoi(s)
	return err == nil && n != 0
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// raw returns the exact text of a direct child (passwords may hold any character).
func raw(e *etree.Element, tag string) string {
	if e == nil {
		return ""
	}
	c := lastChild(e, tag)
	if c == nil {
		return ""
	}
	return content(c)
}

// content returns the text directly inside e.
func content(e *etree.Element) string {
	var sb strings.Builder
	for _, t := range e.Child {
		if cd, ok := t.(*etree.CharData); ok {
			sb.WriteString(cd.Data)
		}
	}
	return sb.String()
}

func text(e *etree.Element, tag string) string { return strings.TrimSpace(raw(e, tag)) }

// lastChild returns the last direct child with that tag: Icecast lets later
// values override earlier ones.
func lastChild(e *etree.Element, tag string) *etree.Element {
	list := e.SelectElements(tag)
	if len(list) == 0 {
		return nil
	}
	return list[len(list)-1]
}

func depthOf(e *etree.Element) int {
	d := 0
	for p := e.Parent(); p != nil; p = p.Parent() {
		d++
	}
	return d // a child of the document has depth 1
}

// addChild appends a child and keeps four-space indentation.
func addChild(parent, child *etree.Element) {
	insertAt := len(parent.Child)
	indent := "\n" + strings.Repeat("    ", depthOf(parent))
	closing := "\n" + strings.Repeat("    ", depthOf(parent)-1)
	if insertAt > 0 {
		if cd, ok := parent.Child[insertAt-1].(*etree.CharData); ok && strings.TrimSpace(cd.Data) == "" {
			insertAt--
			closing = ""
		}
	}
	parent.InsertChildAt(insertAt, etree.NewText(indent))
	parent.InsertChildAt(insertAt+1, child)
	if closing != "" {
		parent.AddChild(etree.NewText(closing))
	}
}

// insertTop puts a new top-level element before <paths>.
func (c *Config) insertTop(child *etree.Element) {
	paths := c.root.SelectElement("paths")
	if paths == nil {
		addChild(c.root, child)
		return
	}
	i := paths.Index()
	c.root.InsertChildAt(i, child)
	c.root.InsertChildAt(i+1, etree.NewText("\n\n    "))
}

// set writes one text child; an empty value removes it.
func set(parent *etree.Element, tag, value string) {
	if value == "" {
		removeAll(parent, tag)
		return
	}
	e := lastChild(parent, tag)
	if e == nil {
		e = etree.NewElement(tag)
		addChild(parent, e)
	}
	for len(e.Child) > 0 {
		e.RemoveChildAt(0)
	}
	e.SetText(value)
}

func remove(parent *etree.Element, child *etree.Element) {
	i := child.Index()
	parent.RemoveChildAt(i)
	if i > 0 && i-1 < len(parent.Child) {
		if cd, ok := parent.Child[i-1].(*etree.CharData); ok && strings.TrimSpace(cd.Data) == "" {
			parent.RemoveChildAt(i - 1)
		}
	}
}

func removeAll(parent *etree.Element, tag string) {
	for _, e := range parent.SelectElements(tag) {
		remove(parent, e)
	}
}

func (c *Config) section(tag string) *etree.Element {
	if e := lastChild(c.root, tag); e != nil {
		return e
	}
	e := etree.NewElement(tag)
	c.insertTop(e)
	return e
}
