package main

import (
	"reflect"
	"strings"
	"testing"
)

func testViewer() *viewer {
	v := &viewer{rows: 4, cols: 40}
	v.beginFile("a.pptx")
	v.slide(slide{number: 1, text: "首頁"})
	v.slide(slide{number: 3, text: "1\n2\n3\n4\n5 Socket"})
	v.slide(slide{number: 4, text: "末頁 socket", notes: "提醒"})
	return v
}

func TestViewerKeys(t *testing.T) {
	cases := []struct {
		keys     string
		cur, top int
	}{
		{"left", 0, 0},
		{"right", 1, 0},
		{"right right right", 2, 0},
		{"right down down down", 1, 2}, // stops at the last line
		{"right space", 1, 2},
		{"right space space", 2, 0},
		{"right space b", 1, 0},
		{"G g", 0, 0},
		{"3 enter", 1, 0}, // original slide number
		{"2 enter", 0, 0}, // no such slide
		{"/ S O C K E T enter", 1, 2},
		{"/ s o c k e t enter n", 2, 0},
		{"/ s o c k e t enter n n", 1, 2},
		{"/ s o c k e t enter N", 2, 0},
		{"/ 提 醒 enter", 2, 1}, // scrolled to the notes
		{"/ q esc right", 1, 0},
		{"n", 0, 0},
	}
	for _, c := range cases {
		v := testViewer()
		for _, k := range strings.Fields(c.keys) {
			if k == "space" {
				k = " "
			}
			if v.handle(k) {
				t.Errorf("%q quit at %q", c.keys, k)
			}
			v.render()
		}
		if v.cur != c.cur || v.top != c.top {
			t.Errorf("%q: page %d top %d, want %d %d", c.keys, v.cur, v.top, c.cur, c.top)
		}
	}
	for _, k := range []string{"q", "ctrl-c"} {
		if !testViewer().handle(k) {
			t.Errorf("%q does not quit", k)
		}
	}
}

func TestViewerRenderFits(t *testing.T) {
	for cols := 1; cols < 100; cols += 7 {
		for rows := 1; rows < 8; rows++ {
			v := testViewer()
			v.rows, v.cols = rows, cols
			v.handle("G")
			if got := strings.Count(v.render(), "\r\n"); got != v.height() {
				t.Errorf("%dx%d: %d lines", rows, cols, got)
			}
			if w := width(v.status(9)); w >= max(cols, 1) {
				t.Errorf("%dx%d: status width %d", rows, cols, w)
			}
		}
	}
}

func TestWrap(t *testing.T) {
	cases := []struct {
		in   string
		cols int
		want []string
	}{
		{"hello big world", 10, []string{"hello big", "world"}},
		{"hello big world", 9, []string{"hello big", "world"}},
		{"abcdefgh", 3, []string{"abc", "def", "gh"}},
		{"網路程式", 5, []string{"網路", "程式"}},
		{"甲\t乙", 20, []string{"甲      乙"}},
		{"a\n\nb", 5, []string{"a", "", "b"}},
	}
	for _, c := range cases {
		if got := wrap(c.in, c.cols); !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.in, c.cols, got, c.want)
		}
	}
}

func TestParseKeys(t *testing.T) {
	keys, rest := parseKeys([]byte("\x1b[C\x1b[5~\x1bOBq\r\x7f\x03網\x1b[200~\x1b\xe7\xb6"))
	want := []string{"right", "pgup", "down", "q", "enter", "backspace", "ctrl-c", "網", "esc"}
	if !reflect.DeepEqual(keys, want) || string(rest) != "\xe7\xb6" {
		t.Errorf("keys %q rest %q", keys, rest)
	}
}
