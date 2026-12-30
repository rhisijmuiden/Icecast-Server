package iceconf

import (
	"fmt"
	"slices"

	"github.com/beevik/etree"
)

// attrs returns every value of an attribute, whatever its namespace: libxml2
// ignores the prefix, so x:type="exec" works in Icecast too.
func attrs(e *etree.Element, key string) []string {
	var out []string
	for _, a := range e.Attr {
		if a.Key == key {
			out = append(out, a.Value)
		}
	}
	return out
}

// execEvents describes everything in the configuration that starts a program:
// <event type="exec"> and the older <on-connect> and <on-disconnect>, which
// Icecast turns into such an event. Names are case-sensitive, as in Icecast.
// Position is ignored on purpose, so a tag in a place that Icecast does not
// read counts as well.
func (c *Config) execEvents() map[string]bool {
	out := map[string]bool{}
	add := func(trigger []string, options [][]string) { out[fmt.Sprintf("%q %q", trigger, options)] = true }
	var walk func(*etree.Element)
	walk = func(e *etree.Element) {
		switch e.Tag {
		case "event":
			if !slices.Contains(attrs(e, "type"), "exec") {
				break
			}
			var options [][]string
			for _, o := range e.ChildElements() {
				options = append(options, attrs(o, "type"), attrs(o, "name"), attrs(o, "value"))
			}
			add(attrs(e, "trigger"), options)
		case "on-connect", "on-disconnect":
			if program := content(e); program != "" {
				add([]string{"source-" + e.Tag[len("on-"):]}, [][]string{nil, {"executable"}, {program}})
			}
		}
		for _, child := range e.ChildElements() {
			walk(child)
		}
	}
	walk(c.root)
	return out
}

// AddsExec is true when c starts a program that current does not start.
func (c *Config) AddsExec(current *Config) bool {
	known := current.execEvents()
	for ev := range c.execEvents() {
		if !known[ev] {
			return true
		}
	}
	return false
}
