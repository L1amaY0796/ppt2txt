// Command ppt2txt extracts plain text from OOXML presentations.
// The specification is in ppt2txt.md.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, defaultLimits))
}

// writeError marks a failure to write to stdout, which ends the whole run.
type writeError struct{ error }

func (e writeError) Unwrap() error { return e.error }

func run(args []string, stdout, stderr io.Writer, lim limits) int {
	o, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "ppt2txt: %v\n執行 ppt2txt --help 查看用法\n", err)
		return exitGeneral
	}
	if o.help {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	if o.version {
		fmt.Fprintln(stdout, "ppt2txt", version)
		return exitOK
	}

	var f sink = newFormatter(stdout, o)
	var v *viewer
	var ttyOut, ttyIn *os.File
	if o.interactive {
		if ttyOut, ttyIn, err = openTerminal(stdout); err != nil {
			fmt.Fprintf(stderr, "ppt2txt: %v\n", err)
			return exitGeneral
		}
		defer ttyIn.Close()
		v = &viewer{}
		f = v
	}
	result := exitOK
	for _, name := range o.files {
		warn := func(format string, a ...any) {
			fmt.Fprintf(stderr, "ppt2txt: %s: %s\n", name, fmt.Sprintf(format, a...))
		}
		err := processFile(name, o, f, lim, warn)
		var we writeError
		if errors.As(err, &we) {
			// Normally SIGPIPE ends the process first; this covers a parent
			// that ignores the signal.
			if !errors.Is(err, syscall.EPIPE) {
				fmt.Fprintf(stderr, "ppt2txt: 寫入失敗：%v\n", err)
				return exitGeneral
			}
			return result
		}
		if err != nil {
			if err != errDamaged {
				warn("%v", err)
			}
			if result == exitOK {
				result = exitCode(err)
			}
		}
	}
	if v != nil && len(v.pages) > 0 {
		if err := v.browse(ttyOut, ttyIn); err != nil {
			fmt.Fprintf(stderr, "ppt2txt: %v\n", err)
			return exitGeneral
		}
	}
	return result
}

// errDamaged means parts of a file were skipped, each already warned about.
var errDamaged = formatError("部分內容損毀")

func processFile(name string, o *options, f sink, lim limits, warn func(string, ...any)) error {
	info, err := os.Stat(name)
	if err != nil {
		return plainPathError(err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("不是一般檔案")
	}
	file, err := os.Open(name)
	if err != nil {
		return plainPathError(err)
	}
	defer file.Close()

	if err := checkContainer(file, info.Size()); err != nil {
		return err
	}
	p, err := openPackage(file, info.Size(), lim)
	if err != nil {
		return err
	}
	parts, err := p.slideParts()
	if err != nil {
		return err
	}
	for _, r := range o.slides {
		if r.hi > len(parts) {
			warn("頁數範圍超出總頁數 %d", len(parts))
			break
		}
	}

	f.beginFile(name)
	damaged := false
	for i, part := range parts {
		n := i + 1
		if !o.selects(n) {
			continue
		}
		s, err := p.readSlide(part, o.includeHidden, o.notes, func(err error) {
			damaged = true
			warn("第 %d 頁部分內容無法讀取：%v", n, err)
		})
		if errors.Is(err, errLimit) {
			return err
		}
		if err != nil {
			damaged = true
			warn("略過損毀的第 %d 頁：%v", n, err)
			continue
		}
		if s.hidden && !o.includeHidden {
			if len(o.slides) > 0 {
				warn("第 %d 頁是隱藏頁，需加上 -H 才會輸出", n)
			}
			continue
		}
		s.number = n
		if err := f.slide(s); err != nil {
			return writeError{err}
		}
	}
	// Covers a file header with no slides after it.
	if err := f.flush(); err != nil {
		return writeError{err}
	}
	if damaged {
		return errDamaged
	}
	return nil
}

// plainPathError drops the "open <path>:" prefix, since the file name is
// already printed.
func plainPathError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
