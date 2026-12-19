package archive

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func entries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[hdr.Name] = string(b)
	}
}

func TestTarPathsKeepsTopLevelNames(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "photos", "a.txt"), "A")
	write(t, filepath.Join(src, "photos", "sub", "b.txt"), "B")
	write(t, filepath.Join(src, "note.txt"), "N")

	var buf bytes.Buffer
	if err := TarPaths([]string{filepath.Join(src, "photos"), filepath.Join(src, "note.txt")}, &buf); err != nil {
		t.Fatal(err)
	}
	got := entries(t, buf.Bytes())
	want := map[string]string{
		"photos/":          "",
		"photos/a.txt":     "A",
		"photos/sub/":      "",
		"photos/sub/b.txt": "B",
		"note.txt":         "N",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestTarPathsSkipsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	src := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret.txt")
	write(t, secret, "do not share")
	write(t, filepath.Join(src, "dir", "ok.txt"), "ok")
	if err := os.Symlink(secret, filepath.Join(src, "dir", "link.txt")); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := TarPaths([]string{filepath.Join(src, "dir")}, &buf); err != nil {
		t.Fatal(err)
	}
	got := entries(t, buf.Bytes())
	if _, ok := got["dir/link.txt"]; ok {
		t.Fatal("symlink was archived")
	}
	if got["dir/ok.txt"] != "ok" {
		t.Fatalf("regular file missing: %v", got)
	}
}

func TestTarPathsWithProgressReports(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "f.txt"), "hello world")
	called := false
	var buf bytes.Buffer
	err := TarPathsWithProgress([]string{filepath.Join(src, "f.txt")}, &buf, func(done, _ int64, name string) {
		called = done > 0 && name == "f.txt"
	})
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("progress callback not invoked")
	}
}

func TestRoundTrip(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "proj", "main.go"), "package main")
	write(t, filepath.Join(src, "readme.md"), "# hi")

	var buf bytes.Buffer
	if err := TarPaths([]string{filepath.Join(src, "proj"), filepath.Join(src, "readme.md")}, &buf); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	top, err := ExtractTar(&buf, dest)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(top)
	want := []string{filepath.Join(dest, "proj"), filepath.Join(dest, "readme.md")}
	if len(top) != 2 || top[0] != want[0] || top[1] != want[1] {
		t.Fatalf("top = %v, want %v", top, want)
	}
	b, err := os.ReadFile(filepath.Join(dest, "proj", "main.go"))
	if err != nil || string(b) != "package main" {
		t.Fatalf("content = %q, %v", b, err)
	}
}

func TestExtractTarRejectsEscapes(t *testing.T) {
	for _, name := range []string{"../evil.txt", "a/../../evil.txt", "/etc/evil.txt"} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			tw := tar.NewWriter(&buf)
			tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 4, Typeflag: tar.TypeReg})
			tw.Write([]byte("evil"))
			tw.Close()

			dest := filepath.Join(t.TempDir(), "dest")
			_, err := ExtractTar(&buf, dest)
			if !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("err = %v, want ErrUnsafePath", err)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "evil.txt")); err == nil {
				t.Fatal("file escaped the destination")
			}
		})
	}
}

func TestExtractTarSkipsSymlinksAndExecBits(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Name: "link", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
	tw.WriteHeader(&tar.Header{Name: "run.sh", Mode: 0o4755, Size: 2, Typeflag: tar.TypeReg})
	tw.Write([]byte("hi"))
	tw.Close()

	dest := t.TempDir()
	if _, err := ExtractTar(&buf, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "link")); err == nil {
		t.Fatal("symlink was created")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dest, "run.sh"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 != 0 || info.Mode()&os.ModeSetuid != 0 {
			t.Fatalf("unexpected mode %v", info.Mode())
		}
	}
}
