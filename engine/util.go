package engine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

func crc32c(b []byte) uint32 { return crc32.Checksum(b, crcTable) }

func randID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// bufPool hands out chunk-sized buffers.
var bufPool = sync.Pool{New: func() interface{} { b := make([]byte, ChunkSize); return &b }}

func getBuf() *[]byte  { return bufPool.Get().(*[]byte) }
func putBuf(b *[]byte) { bufPool.Put(b) }

func numChunks(size int64) int {
	if size <= 0 {
		return 0
	}
	return int((size + ChunkSize - 1) / ChunkSize)
}

func chunkLen(size int64, idx int) int {
	off := int64(idx) * ChunkSize
	n := size - off
	if n > ChunkSize {
		n = ChunkSize
	}
	if n < 0 {
		n = 0
	}
	return int(n)
}

var reservedWin = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// cleanComponent makes one path segment safe on every OS.
func cleanComponent(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 32 || r == 127:
			continue
		case strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if out == "" || out == "." || out == ".." {
		out = "_"
	}
	base := strings.ToUpper(strings.SplitN(out, ".", 2)[0])
	if reservedWin[base] {
		out = "_" + out
	}
	if len(out) > 200 {
		ext := filepath.Ext(out)
		if len(ext) > 20 {
			ext = ""
		}
		out = out[:200-len(ext)] + ext
	}
	return out
}

// cleanRel turns an untrusted relative path into safe segments.
func cleanRel(rel string) ([]string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = path.Clean("/" + rel)
	parts := strings.Split(strings.TrimPrefix(rel, "/"), "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			continue
		}
		out = append(out, cleanComponent(p))
	}
	if len(out) == 0 {
		return nil, errors.New("empty path")
	}
	return out, nil
}

// uniquePath returns p, or "name (1).ext" etc. if p already exists or is reserved.
func uniquePath(p string, taken func(string) bool) string {
	exists := func(c string) bool {
		if taken != nil && taken(c) {
			return true
		}
		_, err := os.Lstat(c)
		return err == nil
	}
	if !exists(p) {
		return p
	}
	dir, base := filepath.Split(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == base { // dotfile
		stem, ext = base, ""
	}
	for i := 1; i < 100000; i++ {
		c := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if !exists(c) {
			return c
		}
	}
	return filepath.Join(dir, randID(4)+"_"+base)
}

func writeJSONFile(p string, v interface{}) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// writeJSONSafe also waits until the data is on the disk, so pulling out a USB
// drive can't leave a half-written file.
func writeJSONSafe(p string, v interface{}) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

func readJSONFile(p string, v interface{}) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func humanSize(n int64) string {
	f := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// ranges compresses sorted indices into [from,to] pairs.
func toRanges(idx []int) [][2]int {
	var out [][2]int
	for _, i := range idx {
		if n := len(out); n > 0 && out[n-1][1] == i-1 {
			out[n-1][1] = i
		} else {
			out = append(out, [2]int{i, i})
		}
	}
	return out
}

func fromRanges(r [][2]int) []int {
	var out []int
	for _, p := range r {
		for i := p[0]; i <= p[1]; i++ {
			out = append(out, i)
		}
	}
	return out
}

func isJunkFile(name string) bool {
	switch strings.ToLower(name) {
	case ".ds_store", "thumbs.db", "desktop.ini", ".localized":
		return true
	}
	return strings.HasPrefix(name, "._")
}

func firstSeg(rel string) string {
	rel = strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "/")
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return rel
}

func titleFor(items []Item) (string, int, int) {
	files, folders := 0, 0
	tops := map[string]bool{}
	var firstFile string
	for _, it := range items {
		top := firstSeg(it.Rel)
		if strings.Contains(it.Rel, "/") {
			if !tops[top] {
				tops[top] = true
				folders++
			}
		}
		if !it.Dir {
			files++
			if firstFile == "" {
				firstFile = path.Base(it.Rel)
			}
		}
	}
	switch {
	case folders == 1 && len(tops) == 1 && allUnder(items, firstKey(tops)):
		return firstKey(tops), files, folders
	case files == 1 && folders == 0:
		return firstFile, files, folders
	case folders == 0:
		return fmt.Sprintf("%s and %d more", firstFile, files-1), files, folders
	default:
		return fmt.Sprintf("%d items", countTop(items)), files, folders
	}
}

func firstKey(m map[string]bool) string {
	for k := range m {
		return k
	}
	return ""
}

func allUnder(items []Item, top string) bool {
	for _, it := range items {
		if firstSeg(it.Rel) != top {
			return false
		}
	}
	return true
}

func countTop(items []Item) int {
	m := map[string]bool{}
	for _, it := range items {
		m[firstSeg(it.Rel)] = true
	}
	return len(m)
}

func trimText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func isPrintableName(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
