package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type page struct {
	file string
	slide
}

func (p page) body() string {
	if p.notes == "" {
		return p.text
	}
	return strings.TrimLeft(p.text+"\n\n[備忘稿]\n"+p.notes, "\n")
}

// viewer is the state of the interactive mode. It knows nothing about the
// terminal: keys go in through handle and screens come out of render. It
// collects slides through the same methods as formatter.
type viewer struct {
	file       string
	pages      []page
	cur, top   int // current page, first visible line
	rows, cols int
	digits     string // page number being typed
	searching  bool
	input      string // search text being typed
	query      *regexp.Regexp
	message    string
}

func (v *viewer) beginFile(name string) { v.file = normalize(name) }

func (v *viewer) slide(s slide) error {
	v.pages = append(v.pages, page{v.file, s})
	return nil
}

func (v *viewer) flush() error { return nil }

func (v *viewer) height() int { return max(v.rows-1, 1) }

func (v *viewer) lines() []string { return wrap(v.pages[v.cur].body(), v.cols) }

func (v *viewer) maxTop() int { return max(len(v.lines())-v.height(), 0) }

func (v *viewer) goTo(i int) {
	v.cur = min(max(i, 0), len(v.pages)-1)
	v.top = 0
}

// handle processes one key and reports whether to quit. Printable keys are
// passed as themselves and special keys by name.
func (v *viewer) handle(key string) (quit bool) {
	v.message = ""
	if key == "ctrl-c" {
		return true
	}
	if v.searching {
		v.handleSearch(key)
		return false
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if len(v.digits) < 6 {
			v.digits += key
		}
		return false
	}
	digits := v.digits
	v.digits = ""
	switch key {
	case "q":
		return true
	case "right", "l", "pgdn":
		v.goTo(v.cur + 1)
	case "left", "h", "pgup":
		v.goTo(v.cur - 1)
	case "enter":
		if digits != "" {
			v.jump(digits)
		} else {
			v.goTo(v.cur + 1)
		}
	case " ":
		if v.top < v.maxTop() {
			v.top = min(v.top+v.height(), v.maxTop())
		} else {
			v.goTo(v.cur + 1)
		}
	case "b":
		if v.top > 0 {
			v.top = max(v.top-v.height(), 0)
		} else {
			v.goTo(v.cur - 1)
		}
	case "down", "j":
		v.top = min(v.top+1, v.maxTop())
	case "up", "k":
		v.top = max(v.top-1, 0)
	case "home", "g":
		v.goTo(0)
	case "end", "G":
		v.goTo(len(v.pages) - 1)
	case "/":
		v.searching, v.input = true, ""
	case "n":
		v.find(v.cur+1, 1)
	case "N":
		v.find(v.cur-1, -1)
	}
	return false
}

// jump goes to an original slide number, within the current file.
func (v *viewer) jump(digits string) {
	n, _ := strconv.Atoi(digits)
	for i, p := range v.pages {
		if p.number == n && p.file == v.pages[v.cur].file {
			v.goTo(i)
			return
		}
	}
	v.message = "沒有第 " + digits + " 頁"
}

func (v *viewer) handleSearch(key string) {
	switch key {
	case "esc":
		v.searching = false
	case "backspace":
		if v.input == "" {
			v.searching = false
			return
		}
		_, n := utf8.DecodeLastRuneInString(v.input)
		v.input = v.input[:len(v.input)-n]
	case "enter":
		v.searching = false
		if v.input == "" {
			v.query = nil
			return
		}
		v.query = regexp.MustCompile("(?i)" + regexp.QuoteMeta(v.input))
		v.find(v.cur, 1)
	default:
		if utf8.RuneCountInString(key) == 1 {
			v.input += key
		}
	}
}

// find moves to the nearest matching page from start, wrapping around.
func (v *viewer) find(start, step int) {
	if v.query == nil {
		v.message = "尚未搜尋，請按 / 輸入關鍵字"
		return
	}
	n := len(v.pages)
	for i := 0; i < n; i++ {
		at := ((start+i*step)%n + n) % n
		if !v.query.MatchString(v.pages[at].body()) {
			continue
		}
		v.goTo(at)
		for j, line := range v.lines() {
			if v.query.MatchString(line) {
				if j >= v.height() {
					v.top = min(j, v.maxTop())
				}
				break
			}
		}
		return
	}
	v.message = "找不到符合的文字"
}

const (
	reverse = "\x1b[7m"
	reset   = "\x1b[0m"
)

func (v *viewer) render() string {
	lines := v.lines()
	v.top = min(v.top, v.maxTop()) // the window may have grown
	var b strings.Builder
	b.WriteString("\x1b[H")
	for i := 0; i < v.height(); i++ {
		if at := v.top + i; at < len(lines) {
			line := lines[at]
			if v.query != nil {
				line = v.query.ReplaceAllString(line, reverse+"${0}"+reset)
			}
			b.WriteString(line)
		}
		b.WriteString("\x1b[K\r\n")
	}
	status := v.status(len(lines))
	b.WriteString(reverse + status + strings.Repeat(" ", max(v.cols-1-width(status), 0)) + reset + "\x1b[K")
	return b.String()
}

func (v *viewer) status(total int) string {
	p := v.pages[v.cur]
	var s string
	switch {
	case v.searching:
		s = "/" + v.input
	case v.digits != "":
		s = " 跳到第 " + v.digits + " 頁（Enter 確認）"
	case v.message != "":
		s = " " + v.message
	default:
		s = fmt.Sprintf(" Slide %d (%d/%d)", p.number, v.cur+1, len(v.pages))
		if p.hidden {
			s += " [隱藏]"
		}
		if v.top+v.height() < total {
			s += " ↓還有內容"
		}
		s += "  ←/→ 換頁  ↑/↓ 捲動  / 搜尋  q 離開  " + p.file
	}
	// One column is left free so the terminal does not wrap.
	end, w := 0, 0
	for i, r := range s {
		if w += runeWidth(r); w > v.cols-1 {
			break
		}
		end = i + utf8.RuneLen(r)
	}
	return s[:end]
}

// wrap breaks text into lines of at most cols columns, preferring spaces.
func wrap(text string, cols int) []string {
	cols = max(cols, 2)
	var out []string
	for _, line := range strings.Split(text, "\n") {
		var cur []rune
		w, space := 0, -1 // space is the index after the last breakable space
		for _, r := range expandTabs(line) {
			rw := runeWidth(r)
			if w+rw > cols {
				if r == ' ' {
					// The space itself becomes the line break.
					out = append(out, string(cur))
					cur, w, space = nil, 0, -1
					continue
				}
				cut := len(cur)
				if space > 0 && rw == 1 {
					cut = space
				}
				out = append(out, strings.TrimRight(string(cur[:cut]), " "))
				cur = append([]rune(nil), cur[cut:]...)
				w, space = width(string(cur)), -1
			}
			cur = append(cur, r)
			w += rw
			if r == ' ' && strings.TrimSpace(string(cur)) != "" {
				space = len(cur)
			}
		}
		out = append(out, string(cur))
	}
	return out
}

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		if r == '\t' {
			n := 8 - w%8
			b.WriteString(strings.Repeat(" ", n))
			w += n
			continue
		}
		b.WriteRune(r)
		w += runeWidth(r)
	}
	return b.String()
}

func width(s string) (w int) {
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// runeWidth approximates the number of terminal columns a rune occupies.
func runeWidth(r rune) int {
	switch {
	case r < 0x300:
		return 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo
		r >= 0x2E80 && r <= 0xA4CF && r != 0x303F, // CJK
		r >= 0xAC00 && r <= 0xD7A3,                // Hangul
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE30 && r <= 0xFE6F,
		r >= 0xFF00 && r <= 0xFF60, // full-width forms
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1F64F, // emoji
		r >= 0x1F900 && r <= 0x1F9FF,
		r >= 0x20000 && r <= 0x3FFFD:
		return 2
	}
	return 1
}

var escapeKeys = map[string]string{
	"[A": "up", "[B": "down", "[C": "right", "[D": "left",
	"OA": "up", "OB": "down", "OC": "right", "OD": "left",
	"[H": "home", "[F": "end", "OH": "home", "OF": "end",
	"[1~": "home", "[4~": "end", "[7~": "home", "[8~": "end",
	"[5~": "pgup", "[6~": "pgdn",
}

// parseKeys splits terminal input into keys. An incomplete UTF-8 character at
// the end is returned as rest, to be completed by the next read.
func parseKeys(b []byte) (keys []string, rest []byte) {
	for len(b) > 0 {
		c := b[0]
		switch {
		case c == 0x1b:
			if len(b) > 2 && (b[1] == '[' || b[1] == 'O') {
				n := 2
				for n < len(b)-1 && (b[n] < 0x40 || b[n] > 0x7e) {
					n++
				}
				if k := escapeKeys[string(b[1:n+1])]; k != "" {
					keys = append(keys, k)
				}
				b = b[n+1:]
				continue
			}
			keys = append(keys, "esc")
		case c == 3:
			keys = append(keys, "ctrl-c")
		case c == '\r' || c == '\n':
			keys = append(keys, "enter")
		case c == 0x7f || c == 8:
			keys = append(keys, "backspace")
		case c >= 0x80:
			if !utf8.FullRune(b) {
				return keys, b
			}
			r, n := utf8.DecodeRune(b)
			if r != utf8.RuneError && !unicode.IsControl(r) {
				keys = append(keys, string(r))
			}
			b = b[n:]
			continue
		case c >= 0x20:
			keys = append(keys, string(rune(c)))
		}
		b = b[1:]
	}
	return keys, nil
}
