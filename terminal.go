package main

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// openTerminal returns the terminals to draw on and to read keys from. Keys
// come from /dev/tty, so the mode also works under xargs.
func openTerminal(stdout io.Writer) (out, in *os.File, err error) {
	out, ok := stdout.(*os.File)
	var t syscall.Termios
	if !ok || ioctl(out, syscall.TCGETS, unsafe.Pointer(&t)) != nil {
		return nil, nil, errors.New("--interactive 需要在終端機中執行")
	}
	in, err = os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, errors.New("--interactive 無法開啟 /dev/tty")
	}
	return out, in, nil
}

// browse runs the interactive mode until the user quits, restoring the
// terminal afterwards.
func (v *viewer) browse(out, in *os.File) error {
	var saved syscall.Termios
	if err := ioctl(in, syscall.TCGETS, unsafe.Pointer(&saved)); err != nil {
		return err
	}
	raw := saved
	raw.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG | syscall.IEXTEN
	raw.Iflag &^= syscall.IXON | syscall.ICRNL
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0

	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGWINCH, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(signals)

	if err := ioctl(in, syscall.TCSETS, unsafe.Pointer(&raw)); err != nil {
		return err
	}
	defer ioctl(in, syscall.TCSETS, unsafe.Pointer(&saved))
	// Use the alternate screen, so the shell's contents come back on exit.
	io.WriteString(out, "\x1b[?1049h\x1b[?25l")
	defer io.WriteString(out, "\x1b[?25h\x1b[?1049l")

	input := make(chan []byte)
	go func() {
		defer close(input)
		for {
			buf := make([]byte, 256)
			n, err := in.Read(buf)
			if err != nil || n == 0 {
				return
			}
			input <- buf[:n]
		}
	}()

	var pending []byte
	for {
		v.rows, v.cols = windowSize(out)
		if _, err := io.WriteString(out, v.render()); err != nil {
			return err
		}
		select {
		case s := <-signals:
			if s != syscall.SIGWINCH {
				return nil
			}
		case b, ok := <-input:
			if !ok {
				return nil
			}
			var keys []string
			keys, pending = parseKeys(append(pending, b...))
			for _, k := range keys {
				if v.handle(k) {
					return nil
				}
			}
		}
	}
}

func windowSize(f *os.File) (rows, cols int) {
	var ws struct{ rows, cols, x, y uint16 }
	if ioctl(f, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)) != nil || ws.rows == 0 || ws.cols == 0 {
		return 24, 80
	}
	return int(ws.rows), int(ws.cols)
}
