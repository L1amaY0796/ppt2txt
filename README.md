# ppt2txt

在 Linux 終端機擷取簡報的純文字，可搭配 `grep` 等工具搜尋，也可以逐頁瀏覽。

支援 `.pptx`、`.pptm`、`.ppsx`、`.potx`，不支援舊版 `.ppt`。

## 安裝

Go 1.27.4 以上

```bash
CGO_ENABLED=0 go build -trimpath -o ~/.local/bin/ppt2txt .
```

## 使用

```bash
ppt2txt lecture.pptx                      # 輸出全部文字
ppt2txt -i lecture.pptx                   # 逐頁瀏覽
ppt2txt -p *.pptx | grep -i "socket"      # 搜尋，顯示檔名與頁碼
ppt2txt -s 1-5,8 -n lecture.pptx          # 指定頁數，包含備忘稿
ppt2txt -f json lecture.pptx              # 每頁輸出一行 JSON
```

瀏覽模式用 `←` `→` 換頁、`/` 搜尋、`q` 離開。完整參數與按鍵見 `ppt2txt --help`。

## 限制

- 不辨識圖片中的文字。
- 不擷取頁尾、註解、數學公式與圖表數值。

## 結束狀態碼

| 代碼 | 意義 |
| :--- | :--- |
| `0` | 成功 |
| `1` | 一般錯誤 |
| `2` | 格式不支援、檔案損毀或超過解壓上限 |
| `3` | 檔案已加密 |

## 測試

```bash
go test ./...
```
