package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unicode/utf16"
)

const (
	nsDecl = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" ` +
		`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
		`xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" ` +
		`xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" ` +
		`xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"`
	relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

func para(runs ...string) string {
	return "<a:p><a:r><a:t>" + strings.Join(runs, "</a:t></a:r><a:r><a:t>") + "</a:t></a:r></a:p>"
}

func shape(body string) string { return "<p:sp><p:txBody>" + body + "</p:txBody></p:sp>" }

func placeholder(typ, text string) string {
	return `<p:sp><p:nvSpPr><p:nvPr><p:ph type="` + typ + `"/></p:nvPr></p:nvSpPr><p:txBody>` + para(text) + `</p:txBody></p:sp>`
}

func sld(attrs, body string) string {
	return "<p:sld " + nsDecl + " " + attrs + "><p:cSld><p:spTree>" + body + "</p:spTree></p:cSld></p:sld>"
}

func relsXML(rels ...string) string { // id, type, target triples
	var b strings.Builder
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 0; i < len(rels); i += 3 {
		fmt.Fprintf(&b, `<Relationship Id="%s" Type="%s%s" Target="%s"/>`, rels[i], relBase, rels[i+1], rels[i+2])
	}
	return b.String() + "</Relationships>"
}

// deck returns the parts of a presentation whose main part is not at the
// usual path. Slide i is stored as slide<i>.xml, in presentation order.
func deck(slides ...string) map[string]string {
	parts := map[string]string{"_rels/.rels": relsXML("rId1", "officeDocument", "/ppt/main.xml")}
	var ids string
	var rels []string
	for i, s := range slides {
		n := fmt.Sprint(i + 1)
		ids += `<p:sldId id="25` + n + `" r:id="s` + n + `"/>`
		rels = append(rels, "s"+n, "slide", "slides/slide"+n+".xml")
		parts["ppt/slides/slide"+n+".xml"] = s
	}
	parts["ppt/main.xml"] = "<p:presentation " + nsDecl + "><p:sldIdLst>" + ids + "</p:sldIdLst></p:presentation>"
	parts["ppt/_rels/main.xml.rels"] = relsXML(rels...)
	return parts
}

func save(t *testing.T, name string, parts map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, body := range parts {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return saveBytes(t, name, buf.Bytes())
}

func saveBytes(t *testing.T, name string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func exec(args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = run(args, &out, &errs, defaultLimits)
	return code, out.String(), errs.String()
}

func expect(t *testing.T, wantCode int, want string, args ...string) string {
	t.Helper()
	code, out, errs := exec(args...)
	if code != wantCode || out != want {
		t.Errorf("args %q\n got code %d, stdout %q\nwant code %d, stdout %q\nstderr: %s", args, code, out, wantCode, want, errs)
	}
	return errs
}

func TestExtraction(t *testing.T) {
	table := `<p:graphicFrame><a:graphic><a:graphicData><a:tbl>` +
		`<a:tr><a:tc><a:txBody>` + para("甲") + para("二行") + `</a:txBody></a:tc><a:tc><a:txBody>` + para("乙") + `</a:txBody></a:tc></a:tr>` +
		`<a:tr><a:tc><a:txBody>` + para("丙") + `</a:txBody></a:tc><a:tc><a:txBody>` + para("丁") + `</a:txBody></a:tc></a:tr>` +
		`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`
	alt := func(choice, fallback string) string {
		return `<mc:AlternateContent><mc:Choice Requires="x">` + choice + `</mc:Choice><mc:Fallback>` + fallback + `</mc:Fallback></mc:AlternateContent>`
	}
	cases := []struct{ name, body, want string }{
		{"chinese", shape(para("網路程式設計")), "網路程式設計\n"},
		{"split runs", shape(para("電腦", "網", "路 ", "Soc", "ket")), "電腦網路 Socket\n"},
		{"break", shape(`<a:p><a:r><a:t>a</a:t></a:r><a:br/><a:r><a:t>b</a:t></a:r></a:p>`), "a\nb\n"},
		{"field", shape(`<a:p><a:r><a:t>共 </a:t></a:r><a:fld type="slidenum"><a:t>3</a:t></a:fld></a:p>`), "共 3\n"},
		{"groups", "<p:grpSp>" + shape(para("外")) + "<p:grpSp>" + shape(para("內")) + "</p:grpSp></p:grpSp>", "外\n內\n"},
		{"table", table, "甲 二行\t乙\n丙\t丁\n"},
		{"alternate uses choice", alt(shape(para("同文")), shape(para("同文"))), "同文\n"},
		{"alternate falls back", alt("<p:pic/>", shape(para("備援"))), "備援\n"},
		{"footers", placeholder("title", "標題") + placeholder("ftr", "頁尾") + placeholder("dt", "日期") + placeholder("sldNum", "9") + shape(para("後文")), "標題\n後文\n"},
		{"math", shape(`<a:p><a:r><a:t>式</a:t></a:r><m:oMath><m:r><m:t>x</m:t><a:t>y</a:t></m:r></m:oMath></a:p>`), "式\n"},
		{"normalize", shape(para("  縮  排 \t") + "<a:p/><a:p/>" + para("尾") + "<a:p/>"), "  縮  排\n\n尾\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expect(t, 0, c.want, "-q", save(t, "a.pptx", deck(sld("", c.body))))
		})
	}
}

func TestSlideOrderFollowsPresentation(t *testing.T) {
	d := deck(sld("", shape(para("檔一"))), sld("", shape(para("檔二"))))
	d["ppt/_rels/main.xml.rels"] = relsXML("s1", "slide", "slides/slide2.xml", "s2", "slide", "slides/slide1.xml")
	expect(t, 0, "檔二\n檔一\n", "-q", save(t, "a.pptx", d))
}

func TestStrictNamespaces(t *testing.T) {
	d := deck(sld("", shape(para("嚴格"))))
	r := strings.NewReplacer(
		"http://schemas.openxmlformats.org/drawingml/2006/main", "http://purl.oclc.org/ooxml/drawingml/main",
		"http://schemas.openxmlformats.org/presentationml/2006/main", "http://purl.oclc.org/ooxml/presentationml/main",
		"http://schemas.openxmlformats.org/officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships")
	for k, v := range d {
		d[k] = r.Replace(v)
	}
	expect(t, 0, "嚴格\n", "-q", save(t, "a.pptx", d))
}

func TestSmartArtAndChart(t *testing.T) {
	d := deck(sld("", `<p:graphicFrame><dgm:relIds r:dm="d1"/></p:graphicFrame>`+
		`<mc:AlternateContent><mc:Choice Requires="cx"><p:graphicFrame><c:chart r:id="c1"/></p:graphicFrame></mc:Choice>`+
		`<mc:Fallback>`+shape(para("此圖表無法顯示"))+`</mc:Fallback></mc:AlternateContent>`+shape(para("末"))))
	d["ppt/slides/_rels/slide1.xml.rels"] = relsXML("d1", "diagramData", "../diagrams/data1.xml", "c1", "chart", "../charts/chart1.xml")
	d["ppt/diagrams/data1.xml"] = "<dgm:dataModel " + nsDecl + "><dgm:ptLst><dgm:pt><dgm:t>" + para("流程") + "</dgm:t></dgm:pt></dgm:ptLst></dgm:dataModel>"
	title := func(s string) string { return "<c:title><c:tx><c:rich>" + para(s) + "</c:rich></c:tx></c:title>" }
	d["ppt/charts/chart1.xml"] = "<c:chartSpace " + nsDecl + "><c:chart>" + title("營收") +
		"<c:ser><c:tx><c:strRef><c:strCache><c:pt><c:v>數列</c:v></c:pt></c:strCache></c:strRef></c:tx></c:ser>" +
		"<c:valAx>" + title("金額") + "</c:valAx></c:chart></c:chartSpace>"
	expect(t, 0, "流程\n營收\n金額\n末\n", "-q", save(t, "a.pptx", d))

	// A damaged chart is reported but does not lose the rest of the slide.
	d["ppt/charts/chart1.xml"] = "<broken"
	if errs := expect(t, 2, "流程\n末\n", "-q", save(t, "a.pptx", d)); !strings.Contains(errs, "第 1 頁") {
		t.Errorf("stderr = %q", errs)
	}
}

func hiddenDeck(t *testing.T) string {
	d := deck(sld("", shape(para("一"))), sld(`show="0"`, shape(para("二"))), sld("", shape(para("三"))))
	d["ppt/slides/_rels/slide3.xml.rels"] = relsXML("n", "notesSlide", "../notesSlides/n.xml")
	d["ppt/notesSlides/n.xml"] = "<p:notes " + nsDecl + "><p:cSld><p:spTree>" + placeholder("hdr", "頁首") + placeholder("body", "備忘") + placeholder("sldNum", "3") + "</p:spTree></p:cSld></p:notes>"
	return save(t, "h.pptx", d)
}

func TestHiddenAndSelection(t *testing.T) {
	f := hiddenDeck(t)
	expect(t, 0, "\n--- Slide 1 ---\n一\n\n--- Slide 3 ---\n三\n", f)
	expect(t, 0, f+":1:一\n"+f+":2:二\n"+f+":3:三\n", "-pH", f)
	expect(t, 0, "[2]\t二\n[3]\t三\n", "-H", "-s2-3", "-S", `[{n}]\t`, f)
	if errs := expect(t, 0, "", "-q", "-s", "2", f); !strings.Contains(errs, "-H") {
		t.Errorf("no hidden-slide notice: %q", errs)
	}
	if errs := expect(t, 0, "三\n", "-q", "--slides=3,9", f); !strings.Contains(errs, "超出") {
		t.Errorf("no range warning: %q", errs)
	}
}

func TestFormats(t *testing.T) {
	f := hiddenDeck(t)
	expect(t, 0, f+":3:三\n"+f+":3:備忘\n", "-pn", "-s3", f)
	expect(t, 0, `{"file":"`+f+`","slide":3,"hidden":false,"text":"三","notes":"備忘"}`+"\n", "-fjson", "-n", "-s3", f)
	expect(t, 0, `{"file":"`+f+`","slide":1,"hidden":false,"text":"一"}`+"\n", "-f", "json", "-s1", f)
	expect(t, 0, "# "+f+"\n\n## Slide 3\n\n三\n\n### Notes\n\n備忘\n\n", "--format", "markdown", "-n", "-s3", f)
	expect(t, 0, "=== "+f+" ===\n\n--- Slide 1 ---\n一\n=== "+f+" ===\n\n--- Slide 1 ---\n一\n", "-s1", f, f)
}

func TestArgumentErrors(t *testing.T) {
	f := hiddenDeck(t)
	for _, args := range [][]string{
		{}, {"-x", f}, {"--nope", f}, {"-"}, {f, "-s"}, {"--notes=1", f},
		{"-s", "5-1", f}, {"-s", "0", f}, {"-s", "a", f}, {"-s", "1,", f}, {"-s", "3-", f},
		{"-f", "xml", f}, {"-p", "-f", "json", f}, {"-p", "-f", "markdown", f},
		{"-i", f}, {"-ip", f}, {"-i", "-f", "json", f},
		{"/nonexistent.pptx"}, {t.TempDir()},
	} {
		expect(t, 1, "", args...)
	}
	if code, out, _ := exec("--help"); code != 0 || !strings.Contains(out, "--line-prefix") {
		t.Error("--help failed")
	}
	expect(t, 0, "ppt2txt "+version+"\n", "--version")
}

// oleFile builds an OLE2 file with the given stream names. With farDir, the
// directory lies beyond the 109 FAT sectors listed in the header, as happens
// in encrypted files over about 7 MB.
func oleFile(farDir bool, names ...string) []byte {
	const free, end = 0xFFFFFFFF, 0xFFFFFFFE
	le := binary.LittleEndian
	dir := uint32(2)
	if farDir {
		dir = 109 * 128
	}
	b := make([]byte, 512*(int(dir)+2))
	copy(b, oleMagic)
	le.PutUint16(b[30:], 9)
	le.PutUint32(b[48:], dir)
	le.PutUint32(b[68:], end)
	for i := 0; i < 109; i++ {
		le.PutUint32(b[76+4*i:], free)
	}
	le.PutUint32(b[76:], 0) // sector 0 is the first FAT sector
	if farDir {
		for i := 0; i < 109; i++ {
			le.PutUint32(b[76+4*i:], 0)
		}
		le.PutUint32(b[68:], 1) // sector 1 is the DIFAT
		difat := b[2*512:]
		le.PutUint32(difat, 3) // sector 3 is the 110th FAT sector
		for i := 1; i < 127; i++ {
			le.PutUint32(difat[4*i:], free)
		}
		le.PutUint32(difat[4*127:], end)
		le.PutUint32(b[4*512:], end)
	} else {
		le.PutUint32(b[512+4*dir:], end)
	}
	for i, n := range names {
		e := b[512*(int(dir)+1)+128*i:]
		for j, u := range utf16.Encode([]rune(n)) {
			le.PutUint16(e[2*j:], u)
		}
		le.PutUint16(e[64:], uint16(2*len(n)+2))
		e[66] = 2
	}
	return b
}

func TestContainers(t *testing.T) {
	expect(t, 3, "", saveBytes(t, "a.pptx", oleFile(false, "EncryptionInfo", "EncryptedPackage")))
	expect(t, 3, "", saveBytes(t, "big.pptx", oleFile(true, "EncryptionInfo", "EncryptedPackage")))
	if errs := expect(t, 2, "", saveBytes(t, "a.ppt", oleFile(false, "PowerPoint Document"))); !strings.Contains(errs, ".ppt") {
		t.Errorf("stderr = %q", errs)
	}
	expect(t, 2, "", saveBytes(t, "a.doc", oleFile(false, "WordDocument")))
	expect(t, 2, "", saveBytes(t, "cut.ppt", oleMagic))
	expect(t, 2, "", saveBytes(t, "empty.pptx", nil))
	expect(t, 2, "", saveBytes(t, "text.pptx", []byte("just some text")))
	expect(t, 2, "", saveBytes(t, "cut.pptx", append(zipMagic, "garbage"...)))
	// A .docx renamed to .pptx.
	expect(t, 2, "", save(t, "fake.pptx", map[string]string{
		"_rels/.rels":       relsXML("rId1", "officeDocument", "word/document.xml"),
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`,
	}))
}

func TestDamagedSlideAndMultipleFiles(t *testing.T) {
	good := save(t, "g.pptx", deck(sld("", shape(para("好")))))
	bad := save(t, "b.pptx", deck("<p:sld", sld("", shape(para("續")))))
	enc := saveBytes(t, "e.pptx", oleFile(false, "EncryptionInfo", "EncryptedPackage"))
	expect(t, 2, "續\n", "-q", bad)
	expect(t, 3, "續\n好\n", "-q", enc, bad, good)
}

func TestLimits(t *testing.T) {
	f := save(t, "a.pptx", deck(sld("", shape(para(strings.Repeat("長", 5000)))), sld("", shape(para("二")))))
	for name, lim := range map[string]limits{
		"part":    {part: 5000, total: 1 << 20, entries: 100},
		"total":   {part: 1 << 20, total: 5000, entries: 100},
		"entries": {part: 1 << 20, total: 1 << 20, entries: 2},
	} {
		var out, errs bytes.Buffer
		if code := run([]string{"-q", f}, &out, &errs, lim); code != 2 || out.Len() != 0 || !strings.Contains(errs.String(), "上限") {
			t.Errorf("%s: code %d, stdout %d bytes, stderr %q", name, code, out.Len(), errs.String())
		}
	}
}

func TestDeepNesting(t *testing.T) {
	f := save(t, "a.pptx", deck(sld("", strings.Repeat("<p:grpSp>", 200000)+strings.Repeat("</p:grpSp>", 200000))))
	expect(t, 2, "", "-q", f)
}

type closedPipe struct{}

func (closedPipe) Write([]byte) (int, error) { return 0, syscall.EPIPE }

func TestClosedPipeIsQuiet(t *testing.T) {
	var errs bytes.Buffer
	if code := run([]string{hiddenDeck(t)}, closedPipe{}, &errs, defaultLimits); code != 0 || errs.Len() != 0 {
		t.Errorf("code %d, stderr %q", code, errs.String())
	}
}
