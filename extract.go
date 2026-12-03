package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Namespaces, with Transitional and Strict URIs folded together.
const (
	nsOther = iota
	nsA     // DrawingML
	nsP     // PresentationML
	nsMC    // markup compatibility
	nsDgm   // SmartArt
)

var namespaces = map[string]int{
	"http://schemas.openxmlformats.org/drawingml/2006/main":       nsA,
	"http://purl.oclc.org/ooxml/drawingml/main":                   nsA,
	"http://schemas.openxmlformats.org/presentationml/2006/main":  nsP,
	"http://purl.oclc.org/ooxml/presentationml/main":              nsP,
	"http://schemas.openxmlformats.org/markup-compatibility/2006": nsMC,
	"http://schemas.openxmlformats.org/drawingml/2006/diagram":    nsDgm,
	"http://purl.oclc.org/ooxml/drawingml/diagram":                nsDgm,
}

func nsOf(n xml.Name) int { return namespaces[n.Space] }

// maxDepth bounds recursion on maliciously nested XML.
const maxDepth = 1000

type slide struct {
	number int
	hidden bool
	text   string
	notes  string
}

// readSlide extracts one slide. A hidden slide is returned without text
// unless includeHidden is set. Problems in related parts (SmartArt, charts,
// notes) go to warn and leave the rest of the slide intact.
func (p *pkg) readSlide(part string, includeHidden, notes bool, warn func(error)) (s slide, err error) {
	defer p.limitError(&err)
	if part == "" {
		return s, errors.New("找不到投影片的關聯")
	}
	rc, err := p.open(part)
	if err != nil {
		return s, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	root, err := rootElement(d)
	if err != nil {
		return s, err
	}
	if nsOf(root.Name) != nsP || root.Name.Local != "sld" {
		return s, fmt.Errorf("%s 不是投影片", part)
	}
	if show := attr(root, "show"); show == "0" || show == "false" {
		s.hidden = true
		if !includeHidden {
			return s, nil
		}
	}

	rels, err := p.rels(part)
	if err != nil {
		if errors.Is(err, errLimit) {
			return s, err
		}
		warn(err)
	}
	w := &walker{d: d}
	w.related = func(id string, isChart bool) ([]string, error) {
		lines, err := p.readRelated(rels[id].target, isChart)
		if err != nil && !errors.Is(err, errLimit) {
			warn(err)
			return nil, nil
		}
		return lines, err
	}
	if err := w.each(w.block); err != nil {
		return s, err
	}
	s.text = normalize(strings.Join(w.lines, "\n"))

	if target := relTarget(rels, "notesSlide"); notes && target != "" {
		lines, err := p.readRelated(target, false)
		if errors.Is(err, errLimit) {
			return s, err
		}
		if err != nil {
			warn(err)
		}
		s.notes = normalize(strings.Join(lines, "\n"))
	}
	return s, nil
}

// readRelated extracts the text of a notes, SmartArt or chart part.
func (p *pkg) readRelated(part string, isChart bool) (_ []string, err error) {
	defer p.limitError(&err)
	if part == "" {
		return nil, errors.New("找不到關聯的內容")
	}
	rc, err := p.open(part)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	w := &walker{d: xml.NewDecoder(rc)}
	if _, err := rootElement(w.d); err != nil {
		return nil, fmt.Errorf("%s：%w", part, err)
	}
	visit := w.block
	if isChart {
		visit = w.chart
	}
	if err := w.each(visit); err != nil {
		return nil, fmt.Errorf("%s：%w", part, err)
	}
	return w.lines, nil
}

// walker streams one XML part and collects its text in document order.
// Each visitor method receives a start element and consumes it entirely.
type walker struct {
	d        *xml.Decoder
	depth    int
	lines    []string
	skipBody bool // inside a footer, date, slide number or header shape
	sawChart bool
	related  func(id string, isChart bool) ([]string, error)
}

func (w *walker) each(visit func(xml.StartElement) error) error {
	w.depth++
	defer func() { w.depth-- }()
	if w.depth > maxDepth {
		return errors.New("XML 巢狀過深")
	}
	for {
		tok, err := w.d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if err := visit(t); err != nil {
				return err
			}
		case xml.EndElement:
			return nil
		}
	}
}

// ignored reports elements that never hold text in scope: extensions and math.
func ignored(n xml.Name) bool {
	return n.Local == "extLst" || n.Local == "oMath" || n.Local == "oMathPara"
}

func (w *walker) block(se xml.StartElement) error {
	if ignored(se.Name) {
		return w.d.Skip()
	}
	switch ns := nsOf(se.Name); {
	case ns == nsA && se.Name.Local == "p":
		text, err := w.paragraph()
		w.lines = append(w.lines, text)
		return err
	case ns == nsA && se.Name.Local == "tbl":
		return w.each(w.tableRow)
	case ns == nsP && se.Name.Local == "sp":
		saved := w.skipBody
		w.skipBody = false
		err := w.each(w.block)
		w.skipBody = saved
		return err
	case ns == nsP && se.Name.Local == "ph":
		switch attr(se, "type") {
		case "ftr", "dt", "sldNum", "hdr":
			w.skipBody = true
		}
		return w.d.Skip()
	case ns == nsP && se.Name.Local == "txBody" && w.skipBody:
		return w.d.Skip()
	case ns == nsMC && se.Name.Local == "AlternateContent":
		start := len(w.lines)
		return w.alternate(w.block, func() bool {
			return strings.TrimSpace(strings.Join(w.lines[start:], "")) != ""
		})
	case ns == nsDgm && se.Name.Local == "relIds":
		return w.follow(relAttr(se, "dm"), false)
	case se.Name.Local == "chart" && relAttr(se, "id") != "":
		w.sawChart = true
		return w.follow(relAttr(se, "id"), true)
	}
	return w.each(w.block)
}

func (w *walker) follow(id string, isChart bool) error {
	if w.related != nil {
		lines, err := w.related(id, isChart)
		if err != nil {
			return err
		}
		w.lines = append(w.lines, lines...)
	}
	return w.d.Skip()
}

// alternate keeps the first Choice that yields text, else the Fallback. The
// Fallback of a chart only says the chart cannot be displayed, so it is never
// used.
func (w *walker) alternate(visit func(xml.StartElement) error, found func() bool) error {
	saved := w.sawChart
	w.sawChart = false
	defer func() { w.sawChart = w.sawChart || saved }()
	return w.each(func(se xml.StartElement) error {
		if found() || w.sawChart {
			return w.d.Skip()
		}
		return w.each(visit)
	})
}

// paragraph joins the runs of an a:p without inserting any spaces.
func (w *walker) paragraph() (string, error) {
	var b strings.Builder
	var inline func(se xml.StartElement) error
	inline = func(se xml.StartElement) error {
		if ignored(se.Name) {
			return w.d.Skip()
		}
		switch ns := nsOf(se.Name); {
		case ns == nsA && se.Name.Local == "t":
			return w.text(&b)
		case ns == nsA && se.Name.Local == "br":
			b.WriteByte('\n')
			return w.d.Skip()
		case ns == nsMC && se.Name.Local == "AlternateContent":
			start := b.Len()
			return w.alternate(inline, func() bool { return b.Len() > start })
		}
		return w.each(inline)
	}
	err := w.each(inline)
	return b.String(), err
}

func (w *walker) text(b *strings.Builder) error {
	for {
		tok, err := w.d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			if err := w.d.Skip(); err != nil {
				return err
			}
		case xml.EndElement:
			return nil
		}
	}
}

// tableRow turns each a:tr into one line with tab-separated cells.
func (w *walker) tableRow(se xml.StartElement) error {
	if se.Name.Local != "tr" {
		return w.d.Skip()
	}
	var cells []string
	err := w.each(func(se xml.StartElement) error {
		if se.Name.Local != "tc" {
			return w.d.Skip()
		}
		saved := w.lines
		w.lines = nil
		err := w.each(w.block)
		var parts []string
		for _, l := range strings.Split(normalize(strings.Join(w.lines, "\n")), "\n") {
			if l != "" {
				parts = append(parts, l)
			}
		}
		w.lines = saved
		cells = append(cells, strings.Join(parts, " "))
		return err
	})
	w.lines = append(w.lines, strings.Join(cells, "\t"))
	return err
}

// chart collects only chart and axis titles.
func (w *walker) chart(se xml.StartElement) error {
	if se.Name.Local == "title" {
		return w.each(w.block)
	}
	return w.each(w.chart)
}

var newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// normalize unifies newlines, drops control characters, strips trailing
// whitespace and collapses runs of blank lines. Blank lines at either end are
// removed; indentation and inner spacing are kept.
func normalize(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, newlines.Replace(s))
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n")
}
