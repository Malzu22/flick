package engine

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func newTestEngine(t *testing.T, name string) (*Engine, string) {
	dir := t.TempDir()
	dl := filepath.Join(dir, "dl")
	e, err := New(Options{DataDir: filepath.Join(dir, "data"), DownloadDir: dl, DeviceName: name, Platform: "linux",
		Port: freePort(t), NoUDP: true, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	return e, dl
}

func hashTree(t *testing.T, root string) map[string][32]byte {
	out := map[string][32]byte{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(p, partialDirName) {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = sha256.Sum256(b)
		return nil
	})
	return out
}

func TestSendFolderAndFiles(t *testing.T) {
	a, _ := newTestEngine(t, "Alpha")
	b, bdl := newTestEngine(t, "Beta")

	src := t.TempDir()
	folder := filepath.Join(src, "Fotos ñ تجربة")
	for i := 0; i < 40; i++ {
		d := filepath.Join(folder, "set"+strconv.Itoa(i%4))
		_ = os.MkdirAll(d, 0o755)
		buf := make([]byte, (i*37731)%300000)
		_, _ = rand.Read(buf)
		_ = os.WriteFile(filepath.Join(d, "img_"+strconv.Itoa(i)+".jpg"), buf, 0o644)
	}
	_ = os.MkdirAll(filepath.Join(folder, "empty"), 0o755)
	big := make([]byte, 3*ChunkSize+12345)
	_, _ = rand.Read(big)
	_ = os.WriteFile(filepath.Join(src, "big.bin"), big, 0o644)

	info, err := a.AddByAddress("127.0.0.1:" + strconv.Itoa(b.lanPort))
	if err != nil || info.ID != b.id {
		t.Fatalf("add by address: %v %v", info, err)
	}
	// Beta trusts Alpha so the transfer is accepted automatically.
	deadline := time.Now().Add(5 * time.Second)
	for b.peer(a.id) == nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	b.SetTrusted(a.id, true)

	ids, err := a.Send([]string{b.id}, []SourceRef{
		{Kind: "path", Ref: folder, Dir: true},
		{Kind: "path", Ref: filepath.Join(src, "big.bin")},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	tr := a.getTransfer(ids[0])
	deadline = time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		v := tr.view()
		if terminal(v.State) {
			if v.State != StDone {
				t.Fatalf("transfer ended %s: %s", v.State, v.Error)
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	want := hashTree(t, src)
	got := hashTree(t, bdl)
	if len(got) != len(want) {
		t.Fatalf("got %d files, want %d", len(got), len(want))
	}
	for k, h := range want {
		if got[k] != h {
			t.Fatalf("file %s differs", k)
		}
	}
	if st, err := os.Stat(filepath.Join(bdl, "Fotos ñ تجربة", "empty")); err != nil || !st.IsDir() {
		t.Fatalf("empty folder missing")
	}
}

func TestMessage(t *testing.T) {
	a, _ := newTestEngine(t, "Alpha")
	b, _ := newTestEngine(t, "Beta")
	if _, err := a.AddByAddress("127.0.0.1:" + strconv.Itoa(b.lanPort)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	b.SetTrusted(a.id, true)
	ids, err := a.Send([]string{b.id}, nil, "hello 👋")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !terminal(a.getTransfer(ids[0]).view().State) {
		time.Sleep(50 * time.Millisecond)
	}
	found := false
	for _, t2 := range b.transferList() {
		if t2.Text == "hello 👋" && t2.State == StDone {
			found = true
		}
	}
	if !found {
		t.Fatal("message not received")
	}
}

func TestCleanRel(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd":  "etc/passwd",
		`a\b\c.txt`:         "a/b/c.txt",
		"CON.txt":           "_CON.txt",
		"what?.jpg":         "what_.jpg",
		"/abs/x":            "abs/x",
		"name. ":            "name",
		"фото/IMG 1.HEIC":   "фото/IMG 1.HEIC",
		"dir/./sub/../file": "dir/file",
	}
	for in, want := range cases {
		segs, err := cleanRel(in)
		if err != nil || strings.Join(segs, "/") != want {
			t.Errorf("cleanRel(%q) = %v %v, want %q", in, segs, err, want)
		}
	}
	if _, err := cleanRel("../.."); err == nil {
		t.Error("expected error for empty path")
	}
}

func TestUniquePath(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "a.txt")
	_ = os.WriteFile(p, []byte("x"), 0o644)
	if got := uniquePath(p, nil); filepath.Base(got) != "a (1).txt" {
		t.Errorf("got %s", got)
	}
	if got := uniquePath(filepath.Join(d, "b.txt"), nil); filepath.Base(got) != "b.txt" {
		t.Errorf("got %s", got)
	}
}

func TestRanges(t *testing.T) {
	r := toRanges([]int{0, 1, 2, 5, 7, 8})
	if len(r) != 3 || r[0] != [2]int{0, 2} || r[2] != [2]int{7, 8} {
		t.Fatalf("ranges %v", r)
	}
	if !bytes.Equal([]byte{byte(len(fromRanges(r)))}, []byte{6}) {
		t.Fatal("fromRanges")
	}
}

func TestParseAddresses(t *testing.T) {
	got := parseAddresses("192.168.1.23/24\n127.0.0.1/8\n169.254.3.4/16\nfe80::1/64\nnonsense\n10.0.2.16/24\n")
	if len(got) != 2 || got[0].String() != "192.168.1.23/24" || got[1].IP.String() != "10.0.2.16" {
		t.Fatalf("%v", got)
	}
	if n := len(subnetHosts(got[0])); n != 253 {
		t.Errorf("%d hosts to look at", n)
	}
	if b := broadcastAddr(got[0]); b.String() != "192.168.1.255" {
		t.Errorf("broadcast %v", b)
	}
}
