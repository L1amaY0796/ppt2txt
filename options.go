package main

import (
	"fmt"
	"strconv"
	"strings"
)

const version = "0.2.0"

const usage = `用法：ppt2txt [options] <file>...

擷取 OOXML 簡報（.pptx、.pptm、.ppsx、.potx）的純文字。

  -s, --slides <range>    指定頁數範圍，如 1-5,8（預設：全部）
  -n, --notes             一併擷取講者備忘稿
  -H, --include-hidden    包含被隱藏的投影片
  -S, --separator <str>   投影片之間的分隔符號，可用 \n、\t、{n}
                          （預設：\n--- Slide {n} ---\n）
  -f, --format <type>     輸出格式：plain、json、markdown（預設：plain）
  -p, --line-prefix       每行加上 file:slide: 前綴（僅限 plain）
  -q, --no-header         不輸出檔名標題與頁碼分隔線
  -i, --interactive       在終端機中逐頁瀏覽
  -h, --help              顯示使用說明
      --version           顯示版本

瀏覽模式按鍵：←/→ 換頁，↑/↓ 捲動，空白鍵/b 往後/往前翻，數字+Enter 跳頁，
              g/G 首頁/末頁，/ 搜尋，n/N 下一個/上一個符合頁，q 離開

結束狀態碼：0 成功，1 一般錯誤，2 格式不支援或損毀，3 檔案已加密
`

type pageRange struct{ lo, hi int }

type options struct {
	slides        []pageRange // empty means all
	notes         bool
	includeHidden bool
	separator     string
	format        string
	linePrefix    bool
	noHeader      bool
	interactive   bool
	help          bool
	version       bool
	files         []string
}

func (o *options) selects(n int) bool {
	for _, r := range o.slides {
		if n >= r.lo && n <= r.hi {
			return true
		}
	}
	return len(o.slides) == 0
}

var longOptions = map[string]byte{
	"slides": 's', "notes": 'n', "include-hidden": 'H', "separator": 'S',
	"format": 'f', "line-prefix": 'p', "no-header": 'q', "interactive": 'i', "help": 'h', "version": 'V',
}

func takesValue(opt byte) bool { return opt == 's' || opt == 'S' || opt == 'f' }

func parseArgs(args []string) (*options, error) {
	o := &options{separator: `\n--- Slide {n} ---\n`, format: "plain"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		// value returns the attached value, or the next argument.
		value := func(attached string, has bool) (string, error) {
			if has {
				return attached, nil
			}
			if i++; i >= len(args) {
				return "", fmt.Errorf("%s 需要一個值", arg)
			}
			return args[i], nil
		}
		switch {
		case arg == "--":
			o.files = append(o.files, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(arg, "--"):
			name, attached, has := strings.Cut(arg[2:], "=")
			opt, ok := longOptions[name]
			if !ok {
				return nil, fmt.Errorf("未知的參數 --%s", name)
			}
			var v string
			if takesValue(opt) {
				var err error
				if v, err = value(attached, has); err != nil {
					return nil, err
				}
			} else if has {
				return nil, fmt.Errorf("--%s 不接受值", name)
			}
			if err := o.set(opt, v); err != nil {
				return nil, err
			}
		case len(arg) > 1 && arg[0] == '-':
			for j := 1; j < len(arg); j++ {
				opt := arg[j]
				if opt == 'V' || !strings.ContainsRune("snHSfpqih", rune(opt)) {
					return nil, fmt.Errorf("未知的參數 %s", arg)
				}
				if !takesValue(opt) {
					if err := o.set(opt, ""); err != nil {
						return nil, err
					}
					continue
				}
				v, err := value(arg[j+1:], j+1 < len(arg))
				if err != nil {
					return nil, err
				}
				if err := o.set(opt, v); err != nil {
					return nil, err
				}
				break
			}
		case arg == "-":
			return nil, fmt.Errorf("v1 尚不支援 stdin")
		default:
			o.files = append(o.files, arg)
		}
	}
	if o.help || o.version {
		return o, nil
	}
	if o.linePrefix && o.format != "plain" {
		return nil, fmt.Errorf("--line-prefix 只能搭配 plain 格式")
	}
	if o.interactive && (o.linePrefix || o.format != "plain") {
		return nil, fmt.Errorf("--interactive 不能搭配 --line-prefix 或其他輸出格式")
	}
	if len(o.files) == 0 {
		return nil, fmt.Errorf("沒有指定檔案")
	}
	return o, nil
}

func (o *options) set(opt byte, v string) (err error) {
	switch opt {
	case 's':
		o.slides, err = parseRanges(v)
	case 'S':
		o.separator = v
	case 'f':
		if v != "plain" && v != "json" && v != "markdown" {
			return fmt.Errorf("未知的輸出格式 %q", v)
		}
		o.format = v
	case 'n':
		o.notes = true
	case 'H':
		o.includeHidden = true
	case 'p':
		o.linePrefix = true
	case 'q':
		o.noHeader = true
	case 'i':
		o.interactive = true
	case 'h':
		o.help = true
	case 'V':
		o.version = true
	}
	return err
}

func parseRanges(s string) ([]pageRange, error) {
	var out []pageRange
	for _, item := range strings.Split(s, ",") {
		a, b, isRange := strings.Cut(item, "-")
		if !isRange {
			b = a
		}
		lo, errLo := strconv.ParseUint(a, 10, 31)
		hi, errHi := strconv.ParseUint(b, 10, 31)
		if errLo != nil || errHi != nil || lo < 1 || lo > hi {
			return nil, fmt.Errorf("無效的頁數範圍 %q", s)
		}
		out = append(out, pageRange{int(lo), int(hi)})
	}
	return out, nil
}
