package main

import (
	"bufio"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var logDatePrefix = regexp.MustCompile(`^\s*\[?(\d{4}-\d{2}-\d{2})[T ]\d{2}:\d{2}:\d{2}`)

func serveLogQuery(w http.ResponseWriter, r *http.Request, path, root string) bool {
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode == "" {
		return false
	}
	var start, end int
	if mode == "range" || mode == "date" {
		var err error
		start, err = strconv.Atoi(q.Get("start"))
		if err != nil || start < 1 {
			http.Error(w, "起始行必须为正整数", http.StatusBadRequest)
			return true
		}
		end, err = strconv.Atoi(q.Get("end"))
		if err != nil || end < start {
			http.Error(w, "结束行必须为整数且不得小于起始行", http.StatusBadRequest)
			return true
		}
	} else if mode != "download" && mode != "count" {
		http.Error(w, "未知的日志查看方式", http.StatusBadRequest)
		return true
	}
	date := ""
	if mode == "date" || mode == "count" {
		date = q.Get("date")
		if mode == "date" || date != "" {
			if _, err := time.Parse("2006-01-02", date); err != nil {
				http.Error(w, "请选择有效日期", http.StatusBadRequest)
				return true
			}
		}
	}

	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	resolved, err := filepath.EvalSymlinks(path)
	if rootErr != nil || err != nil {
		http.NotFound(w, r)
		return true
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return true
	}
	f, err := os.Open(resolved)
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return true
	}
	if mode == "download" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(path)}))
		http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
		return true
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	src := io.LimitReader(f, info.Size())
	if mode == "count" {
		count, err := writeLogPage(nil, src, 0, 0, date)
		if err != nil {
			http.Error(w, "统计日志行数失败", http.StatusInternalServerError)
			return true
		}
		io.WriteString(w, strconv.Itoa(count))
		return true
	}
	writeLogPage(w, src, start, end, date)
	return true
}

// For a date query, line numbers count only matching lines, including continuations.
func writeLogPage(dst io.Writer, src io.Reader, start, end int, date string) (int, error) {
	reader := bufio.NewReader(src)
	count := 0
	matches := date == ""
	for dst == nil || count < end {
		line, err := reader.ReadString('\n')
		if len(line) != 0 {
			if date != "" {
				if stamp := logDatePrefix.FindStringSubmatch(line); stamp != nil {
					matches = stamp[1] == date
				}
			}
			if matches {
				count++
				if dst != nil && count >= start {
					if _, writeErr := io.WriteString(dst, line); writeErr != nil {
						return count, writeErr
					}
				}
			}
		}
		if err == io.EOF {
			return count, nil
		}
		if err != nil {
			return count, err
		}
	}
	return count, nil
}
