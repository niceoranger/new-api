// Package pelican defines the fixed drawing task and its deterministic SVG rubric.
package pelican

import (
	"encoding/xml"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const Prompt string = `Draw an animated pelican riding a bicycle. Return only one complete, standalone SVG with xmlns="http://www.w3.org/2000/svg" and viewBox="0 0 800 500", under 128 KiB. Make the bird recognizable, sitting on the saddle with its feet pedaling. Draw the frame, handlebars, tires and contrasting spokes.
Use absolute numeric coordinates, solid colors and SVG presentation attributes. Use only svg, g, path, circle, ellipse, line, rect, polygon, polyline, title, desc and animateTransform. No scripts, CSS, references, external resources or static transforms. Use these exact unique IDs:
- Draw two separate, similarly sized wheels side by side in <g id="rear-wheel"> and <g id="front-wheel">. Put a circle with cx, cy and r directly inside each group for its rim, along with spokes.
- In <g id="crank"> draw a line or path for the crank arm and two rects with id="left-pedal" and id="right-pedal" on opposite ends. Make all three direct children.
- In <g id="pelican"> draw separate filled shapes with id="body", id="head", id="beak" (long bill) and id="pouch" (throat pouch) as direct children. Add wings, eyes and legs.
- Inside each of the two wheel groups and the crank group, add a direct child <animateTransform attributeName="transform" type="rotate" from="0 X Y" to="360 X Y" dur="1s" repeatCount="indefinite"/>. Replace X Y with that group's actual axle coordinates. Use SMIL to loop smoothly.`

const MaxSVGBytes = 128 << 10

var (
	ErrIncomplete = errors.New("missing or incomplete SVG")
	ErrUnsafe     = errors.New("unsupported or unsafe SVG")
	ErrTooLarge   = errors.New("SVG exceeds size or complexity limits")
)

const svgNS = "http://www.w3.org/2000/svg"

var (
	svgStart        = regexp.MustCompile(`<svg[\s/>]`)
	prolog          = regexp.MustCompile(`(?i)<!DOCTYPE\s+svg\b|<!ENTITY\b|<\?xml-stylesheet\b`)
	paint           = regexp.MustCompile(`^(?:#[a-fA-F0-9]{3,8}|[a-zA-Z]+|(?:rgb|hsl)a?\([0-9.,%\s/+\-]+\))$`)
	clock           = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:ms|s)?$`)
	animationValues = regexp.MustCompile(`^[0-9eE.,;+\s-]+$`)
)

type element struct {
	tag    string
	attr   map[string]string
	parent *element
}

// Analyze isolates the first SVG and re-encodes the allowed subset for image-only
// display. A complete drawing may earn zero points. Errors never return partial data.
func Analyze(text string) (svg string, passed []string, err error) {
	if len(text) > 2*MaxSVGBytes {
		return "", nil, ErrTooLarge
	}
	start := svgStart.FindStringIndex(text)
	if start == nil {
		return "", nil, ErrIncomplete
	}
	if prolog.MatchString(text[:start[0]]) {
		return "", nil, ErrUnsafe
	}

	dec := xml.NewDecoder(strings.NewReader(text[start[0]:]))
	var out strings.Builder
	enc := xml.NewEncoder(&out)
	var nodes []*element
	var parent *element
	ids := make(map[string]bool)
	depth := 0
	for {
		token, err := dec.Token()
		if dec.InputOffset() > MaxSVGBytes {
			return "", nil, ErrTooLarge
		}
		if err != nil {
			return "", nil, ErrIncomplete
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 32 || len(nodes) >= 2048 || len(t.Attr) > 32 {
				return "", nil, ErrTooLarge
			}
			n := &element{tag: t.Name.Local, attr: make(map[string]string), parent: parent}
			if t.Name.Space != "" && t.Name.Space != svgNS || !n.allowedTag() {
				return "", nil, ErrUnsafe
			}
			// Rebuild names with one canonical default namespace. Never copy prefixes.
			clean := xml.StartElement{Name: xml.Name{Local: n.tag}}
			if parent == nil {
				clean.Attr = append(clean.Attr, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: svgNS})
			}
			for _, a := range t.Attr {
				key := a.Name.Local
				if _, exists := n.attr[key]; exists {
					return "", nil, ErrUnsafe
				}
				n.attr[key] = a.Value
				if a.Name.Space == "xmlns" && key == "xlink" && a.Value == "http://www.w3.org/1999/xlink" {
					continue
				}
				if a.Name.Space != "" {
					return "", nil, ErrUnsafe
				}
				if key == "xmlns" && a.Value == svgNS {
					continue
				}
				if !n.allowedAttr(key, a.Value) {
					return "", nil, ErrUnsafe
				}
				if key == "id" {
					if ids[a.Value] {
						return "", nil, ErrUnsafe
					}
					ids[a.Value] = true
				}
				clean.Attr = append(clean.Attr, a)
			}
			token = clean
			nodes = append(nodes, n)
			parent = n
		case xml.EndElement:
			token = xml.EndElement{Name: xml.Name{Local: t.Name.Local}}
			depth--
			parent = parent.parent
		case xml.CharData:
			if parent.tag != "title" && parent.tag != "desc" && parent.tag != "text" {
				continue
			}
		case xml.Comment:
			continue
		default:
			return "", nil, ErrUnsafe
		}
		if err := enc.EncodeToken(token); err != nil {
			return "", nil, ErrIncomplete
		}
		if depth == 0 {
			if err := enc.Close(); err != nil {
				return "", nil, ErrIncomplete
			}
			if out.Len() > MaxSVGBytes {
				return "", nil, ErrTooLarge
			}
			return out.String(), score(nodes), nil
		}
	}
}

func (n *element) allowedTag() bool {
	if n.parent == nil {
		return n.tag == "svg"
	}
	switch n.parent.tag {
	case "title", "desc", "animate", "animateTransform":
		return false
	}
	switch n.tag {
	case "animateTransform", "animate", "title", "desc":
		return true
	case "g", "path", "circle", "ellipse", "line", "rect", "polygon", "polyline", "text":
		return n.parent.tag == "g" || n.parent.tag == "svg"
	}
	return false
}

func (n *element) allowedAttr(key, value string) bool {
	if key == "id" {
		return value != "" && !strings.ContainsAny(value, " \t\r\n")
	}
	if n.tag == "animate" || n.tag == "animateTransform" {
		switch key {
		case "attributeName":
			if n.tag == "animateTransform" {
				return value == "transform"
			}
			switch value {
			case "x", "y", "cx", "cy", "r", "rx", "ry", "opacity", "stroke-width", "stroke-dashoffset":
				return true
			}
		case "type":
			return n.tag == "animateTransform" && slices.Contains([]string{"rotate", "translate", "scale", "skewX", "skewY"}, value)
		case "attributeType":
			return value == "XML" || value == "auto"
		case "begin", "dur":
			return clock.MatchString(value)
		case "fill":
			return value == "freeze" || value == "remove"
		case "values", "from", "to", "by", "keyTimes", "keySplines":
			return animationValues.MatchString(value)
		case "repeatCount":
			return value == "indefinite" || animationValues.MatchString(value)
		case "calcMode":
			return slices.Contains([]string{"linear", "discrete", "paced", "spline"}, value)
		case "additive":
			return value == "replace" || value == "sum"
		case "accumulate":
			return value == "none" || value == "sum"
		}
		return false
	}
	switch key {
	case "fill", "stroke", "color":
		return paint.MatchString(strings.TrimSpace(value))
	case "viewBox", "version", "preserveAspectRatio", "width", "height", "x", "y", "x1", "y1", "x2", "y2",
		"r", "cx", "cy", "rx", "ry", "d", "points", "transform", "opacity", "fill-opacity", "fill-rule",
		"stroke-width", "stroke-opacity", "stroke-linecap", "stroke-linejoin", "stroke-miterlimit", "stroke-dasharray",
		"stroke-dashoffset", "vector-effect", "paint-order", "role", "aria-label", "aria-labelledby", "font-size", "text-anchor":
		return true
	}
	return false
}

type point struct{ x, y float64 }

func numbers(s string) []float64 {
	fields := strings.Fields(strings.ReplaceAll(s, ",", " "))
	values := make([]float64, len(fields))
	for i, field := range fields {
		v, err := strconv.ParseFloat(field, 64)
		if err != nil || math.IsNaN(v) || math.Abs(v) > 1e6 {
			return nil
		}
		values[i] = v
	}
	return values
}

func number(s string) float64 {
	if v := numbers(s); len(v) == 1 {
		return v[0]
	}
	return 0
}

func (n *element) drawn() bool {
	a := n.attr
	switch n.tag {
	case "circle":
		return number(a["r"]) > 0
	case "ellipse":
		return number(a["rx"]) > 0 && number(a["ry"]) > 0
	case "rect":
		return number(a["width"]) > 0 && number(a["height"]) > 0
	case "line":
		return number(a["x1"]) != number(a["x2"]) || number(a["y1"]) != number(a["y2"])
	case "path":
		d := strings.TrimSpace(a["d"])
		return len(d) > 4 && (d[0] == 'M' || d[0] == 'm') && strings.ContainsAny(d, "LlHhVvCcSsQqTtAa")
	case "polygon", "polyline":
		return len(numbers(a["points"])) >= 6
	}
	return false
}

// motion distinguishes a changing animation from a static or empty SMIL tag.
// A rotation has a fixed local pivot, defaulting to the origin for a lone angle.
func (n *element) motion() (moving bool, pivot *point) {
	a := n.attr
	if a["attributeName"] == "" || number(strings.TrimRight(a["dur"], "ms")) <= 0 {
		return false, nil
	}
	frames := strings.Split(a["values"], ";")
	if a["values"] == "" {
		frames = []string{a["from"], a["to"]}
	}
	first := numbers(frames[0])
	if len(first) == 0 || len(first) > 3 {
		return false, nil
	}
	switch a["type"] {
	case "rotate":
		if len(first) == 2 {
			return false, nil
		}
		pivot = &point{}
		if len(first) == 3 {
			pivot.x, pivot.y = first[1], first[2]
		}
	case "scale", "translate":
		if len(first) > 2 {
			return false, nil
		}
	default:
		if len(first) != 1 || n.tag == "animateTransform" && a["type"] == "" {
			return false, nil
		}
	}
	for _, frame := range frames[1:] {
		values := numbers(frame)
		if len(values) != len(first) || pivot != nil && !slices.Equal(first[1:], values[1:]) {
			return false, nil
		}
		moving = moving || !slices.Equal(first, values)
	}
	return moving, pivot
}

func score(nodes []*element) []string {
	view := numbers(nodes[0].attr["viewBox"])
	canvas := len(view) == 4 && view[2] >= 10 && view[3] >= 10 && view[2] <= 16384 && view[3] <= 16384
	type rim struct {
		center point
		radius float64
	}
	rims := make(map[string]rim)
	turns := make(map[string]point)
	pedals := make(map[string]point)
	bird := make(map[string]bool)
	var arm, loop bool
	for _, n := range nodes[1:] {
		group := n.parent.attr["id"]
		if n.tag == "animateTransform" || n.tag == "animate" {
			moving, pivot := n.motion()
			if !moving {
				continue
			}
			repeat := n.attr["repeatCount"]
			loop = loop || repeat == "indefinite" || number(repeat) > 1
			if pivot != nil && n.parent.tag == "g" {
				turns[group] = *pivot
			}
			continue
		}
		if n.parent.tag != "g" || !n.drawn() {
			continue
		}
		a := n.attr
		switch group {
		case "rear-wheel", "front-wheel":
			if r := number(a["r"]); n.tag == "circle" && r > rims[group].radius && a["transform"] == "" && n.parent.attr["transform"] == "" {
				rims[group] = rim{point{number(a["cx"]), number(a["cy"])}, r}
			}
		case "crank":
			arm = arm || n.tag == "line" || n.tag == "path"
			if n.tag == "rect" {
				pedals[a["id"]] = point{number(a["x"]) + number(a["width"])/2, number(a["y"]) + number(a["height"])/2}
			}
		case "pelican":
			bird[a["id"]] = n.tag != "line" && a["fill"] != "none"
		}
	}
	rear, front := rims["rear-wheel"], rims["front-wheel"]
	r := max(rear.radius, front.radius)
	wheels := r > 0 && min(rear.radius, front.radius) >= r/2 && math.Abs(rear.center.x-front.center.x) >= rear.radius+front.radius && math.Abs(rear.center.y-front.center.y) <= r
	backTurn, backOK := turns["rear-wheel"]
	frontTurn, frontOK := turns["front-wheel"]
	rotation := wheels && backOK && frontOK && backTurn == rear.center && frontTurn == front.center
	left, leftOK := pedals["left-pedal"]
	right, rightOK := pedals["right-pedal"]
	axle, spinning := turns["crank"]
	// An obtuse angle at the axle puts the pedals on opposite sides of it.
	opposite := (left.x-axle.x)*(right.x-axle.x)+(left.y-axle.y)*(right.y-axle.y) < 0
	pedaling := arm && spinning && leftOK && rightOK && opposite
	pelican := bird["body"] && bird["head"] && bird["beak"] && bird["pouch"]

	passed := []string{}
	for _, criterion := range []struct {
		id string
		ok bool
	}{
		{"canvas", canvas}, {"wheels", wheels}, {"rotation", rotation},
		{"pedals", pedaling}, {"pelican", pelican}, {"loop", loop},
	} {
		if criterion.ok {
			passed = append(passed, criterion.id)
		}
	}
	return passed
}
