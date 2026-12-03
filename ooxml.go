package main

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

// limits guard against ZIP bombs.
type limits struct {
	part    int64 // decompressed bytes per XML part
	total   int64 // decompressed bytes per presentation
	entries int   // files in the ZIP
}

var defaultLimits = limits{part: 50 << 20, total: 500 << 20, entries: 10000}

var errLimit = formatError("超過解壓上限")

// pkg is an opened OOXML package.
type pkg struct {
	files map[string]*zip.File // keyed by lower-case part name
	lim   limits
	read  int64
	over  bool // a limit was exceeded
}

func openPackage(r io.ReaderAt, size int64, lim limits) (*pkg, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, formatError("ZIP 損毀：" + err.Error())
	}
	if len(zr.File) > lim.entries {
		return nil, errLimit
	}
	p := &pkg{files: make(map[string]*zip.File, len(zr.File)), lim: lim}
	for _, f := range zr.File {
		p.files[strings.ToLower(f.Name)] = f
	}
	return p, nil
}

// limitedReader counts the bytes actually decompressed, since the sizes in
// the ZIP headers cannot be trusted.
type limitedReader struct {
	io.ReadCloser
	p    *pkg
	read int64
}

func (l *limitedReader) Read(b []byte) (int, error) {
	n, err := l.ReadCloser.Read(b)
	l.read += int64(n)
	l.p.read += int64(n)
	if l.read > l.p.lim.part || l.p.read > l.p.lim.total {
		l.p.over = true
		return 0, errLimit
	}
	return n, err
}

// limitError replaces *err once a limit was exceeded. The XML decoder may
// report the cut-off as a syntax error instead of passing errLimit on.
func (p *pkg) limitError(err *error) {
	if p.over {
		*err = errLimit
	}
}

func (p *pkg) has(name string) bool { return p.files[strings.ToLower(name)] != nil }

func (p *pkg) open(name string) (io.ReadCloser, error) {
	f := p.files[strings.ToLower(name)]
	if f == nil {
		return nil, fmt.Errorf("找不到 %s", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%s：%w", name, err)
	}
	return &limitedReader{ReadCloser: rc, p: p}, nil
}

type relationship struct {
	typ, target string
}

// rels reads the relationships of a part; "" means the package itself.
// Targets are resolved to part names.
func (p *pkg) rels(part string) (_ map[string]relationship, err error) {
	defer p.limitError(&err)
	dir, base := path.Split(part)
	name := dir + "_rels/" + base + ".rels"
	out := map[string]relationship{}
	if !p.has(name) {
		return out, nil
	}
	rc, err := p.open(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s：%w", name, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" || attr(se, "TargetMode") == "External" {
			continue
		}
		target := attr(se, "Target")
		if u, err := url.PathUnescape(target); err == nil {
			target = u
		}
		if !strings.HasPrefix(target, "/") {
			target = "/" + dir + target
		}
		out[attr(se, "Id")] = relationship{
			typ:    attr(se, "Type"),
			target: strings.TrimPrefix(path.Clean(target), "/"),
		}
	}
}

// relTarget finds a relationship by the last segment of its type, which is
// the same in Transitional and Strict OOXML.
func relTarget(rels map[string]relationship, kind string) string {
	for _, r := range rels {
		if strings.HasSuffix(r.typ, "/"+kind) {
			return r.target
		}
	}
	return ""
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Space == "" && a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// relAttr reads an attribute in the relationships namespace, such as r:id.
func relAttr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local && strings.HasSuffix(a.Name.Space, "/relationships") {
			return a.Value
		}
	}
	return ""
}

// slideParts returns the slide part names in presentation order. A slide
// whose relationship is missing is returned as "", so numbering is kept.
func (p *pkg) slideParts() (_ []string, err error) {
	defer p.limitError(&err)
	rootRels, err := p.rels("")
	if err != nil {
		return nil, asFormatError(err)
	}
	main := relTarget(rootRels, "officeDocument")
	if main == "" {
		return nil, formatError("不是 OOXML 簡報檔")
	}
	rc, err := p.open(main)
	if err != nil {
		return nil, asFormatError(err)
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	root, err := rootElement(d)
	if err != nil {
		return nil, asFormatError(err)
	}
	if nsOf(root.Name) != nsP || root.Name.Local != "presentation" {
		return nil, formatError("不是 OOXML 簡報檔")
	}
	rels, err := p.rels(main)
	if err != nil {
		return nil, asFormatError(err)
	}
	var parts []string
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, asFormatError(err)
		}
		if se, ok := tok.(xml.StartElement); ok && nsOf(se.Name) == nsP && se.Name.Local == "sldId" {
			parts = append(parts, rels[relAttr(se, "id")].target)
		}
	}
}

func rootElement(d *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return xml.StartElement{}, err
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se, nil
		}
	}
}

// asFormatError reports damaged content as exit code 2, keeping errors that
// already carry a code.
func asFormatError(err error) error {
	var ce *codedError
	if errors.As(err, &ce) {
		return err
	}
	return formatError("檔案損毀：" + err.Error())
}
