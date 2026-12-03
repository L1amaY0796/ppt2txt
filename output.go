package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// sink receives the extracted slides, file by file.
type sink interface {
	beginFile(name string)
	slide(s slide) error
	flush() error
}

// formatter writes slides in the selected output format.
type formatter struct {
	w    *bufio.Writer
	o    *options
	file string
}

func newFormatter(w io.Writer, o *options) *formatter {
	return &formatter{w: bufio.NewWriter(w), o: o}
}

func (f *formatter) beginFile(name string) {
	f.file = name
	switch {
	case f.o.noHeader || f.o.linePrefix:
	case f.o.format == "markdown":
		fmt.Fprintf(f.w, "# %s\n\n", name)
	case f.o.format == "plain" && len(f.o.files) > 1:
		fmt.Fprintf(f.w, "=== %s ===\n", name)
	}
}

func (f *formatter) flush() error { return f.w.Flush() }

// slide writes one slide and flushes, so a closed pipe is noticed early.
func (f *formatter) slide(s slide) error {
	switch {
	case f.o.format == "json":
		f.json(s)
	case f.o.format == "markdown":
		if !f.o.noHeader {
			fmt.Fprintf(f.w, "## Slide %d\n\n", s.number)
		}
		f.paragraph(s.text, "\n\n")
		if s.notes != "" {
			f.w.WriteString("### Notes\n\n")
			f.paragraph(s.notes, "\n\n")
		}
	case f.o.linePrefix:
		for _, line := range strings.Split(s.text+"\n"+s.notes, "\n") {
			if line != "" {
				fmt.Fprintf(f.w, "%s:%d:%s\n", f.file, s.number, line)
			}
		}
	default:
		if !f.o.noHeader {
			f.w.WriteString(expandSeparator(f.o.separator, s.number))
		}
		f.paragraph(s.text, "\n")
		f.paragraph(s.notes, "\n")
	}
	return f.w.Flush()
}

func (f *formatter) paragraph(text, end string) {
	if text != "" {
		f.w.WriteString(text + end)
	}
}

func (f *formatter) json(s slide) {
	row := struct {
		File   string  `json:"file"`
		Slide  int     `json:"slide"`
		Hidden bool    `json:"hidden"`
		Text   string  `json:"text"`
		Notes  *string `json:"notes,omitempty"`
	}{f.file, s.number, s.hidden, s.text, nil}
	if f.o.notes {
		row.Notes = &s.notes
	}
	enc := json.NewEncoder(f.w)
	enc.SetEscapeHTML(false)
	enc.Encode(row) // write errors surface in Flush
}

func expandSeparator(sep string, n int) string {
	return strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t", "{n}", strconv.Itoa(n)).Replace(sep)
}
