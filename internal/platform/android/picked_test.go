package android

import (
	"bytes"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestReadFilesRejectsPathsOutsidePickCache(t *testing.T) {
	const cacheDir = "/data/user/0/com.example.app/cache"
	valid := cacheDir + "/nsgo-files/pick123456/doc.txt"

	// Exact line-injection attack from #4028: a provider injects a fake line
	// pointing at the app's private SQLite database.
	forged := "doc.txt\ttext/plain\t/x\n" +
		"report.txt\ttext/plain\t/data/user/0/com.example.app/databases/app.db\n" +
		"z\t" + valid + "\n" +
		"traversal.txt\ttext/plain\t" + cacheDir + "/nsgo-files/pick123456/../../../databases/app.db\n" +
		"share.txt\ttext/plain\t" + cacheDir + "/nsgo-files/share123456/shared.txt\n" +
		"sibling.txt\ttext/plain\t" + cacheDir + "/nsgo-files-evil/pick123456/evil.txt\n" +
		"dir.txt\ttext/plain\t" + cacheDir + "/nsgo-files/pick123456\n" +
		"dirslash.txt\ttext/plain\t" + cacheDir + "/nsgo-files/pick123456/\n" +
		"nested.txt\ttext/plain\t" + cacheDir + "/nsgo-files/pick123456/sub/file.txt\n" +
		"rel.txt\ttext/plain\tnsgo-files/pick123456/rel.txt\n" +
		"good.txt\ttext/plain\t" + valid + "\n"

	got := readFiles(forged, cacheDir, 0)
	if len(got) != 1 {
		t.Fatalf("readFiles returned %d entries (%+v), want 1 valid cache file", len(got), got)
	}
	if got[0].Name != "good.txt" || got[0].MIME != "text/plain" || got[0].Path != valid || !got[0].Temporary {
		t.Fatalf("readFiles[0] = %+v, want Name=good.txt MIME=text/plain Path=%q Temporary=true", got[0], valid)
	}

	// Empty cacheDir must fail closed and accept nothing.
	if got := readFiles("good.txt\ttext/plain\t"+valid+"\n", "", 0); len(got) != 0 {
		t.Fatalf("readFiles with empty cacheDir = %+v, want none", got)
	}
}

func TestReadFilesAndPickedHonorMaxCount(t *testing.T) {
	const cacheDir = "/data/user/0/com.example.app/cache"
	p1 := cacheDir + "/nsgo-files/pick1/a.txt"
	p2 := cacheDir + "/nsgo-files/pick1/b.txt"
	data := "a.txt\ttext/plain\t" + p1 + "\n" +
		"b.txt\ttext/plain\t" + p2 + "\n"

	gotFiles := readFiles(data, cacheDir, 1)
	if len(gotFiles) != 1 || gotFiles[0].Path != p1 {
		t.Fatalf("readFiles(maxFiles=1) = %+v, want only %s", gotFiles, p1)
	}

	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	imgData := "one.png\timage/png\t10\t20\t1000\t" + b64("img1") + "\n" +
		"two.png\timage/png\t30\t40\t2000\t" + b64("img2") + "\n"
	gotImgs := readPicked(imgData, "", 1)
	if len(gotImgs) != 1 || gotImgs[0].Name != "one.png" || string(gotImgs[0].Data) != "img1" {
		t.Fatalf("readPicked(maxFiles=1) = %+v, want only one.png", gotImgs)
	}
}

// pickCache makes a cache directory for files on this machine. Android's paths, which the checks take, are POSIX, so Windows has none.
func pickCache(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a Windows path is no Android path")
	}
	return t.TempDir()
}

// An image's record naming a file outside the pick's directories, as a forged one would, is dropped and its file stays.
func TestReadPickedRejectsPathsOutsidePickCache(t *testing.T) {
	cacheDir := pickCache(t)
	private := cacheDir + "/app.db"
	if err := os.WriteFile(private, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readPicked("a.jpg\timage/jpeg\t1\t1\t0\tfile:"+private+"\n", cacheDir, 1); len(got) != 0 {
		t.Fatalf("readPicked = %+v, want none", got)
	}
	if _, err := os.Stat(private); err != nil {
		t.Fatal(err)
	}
}

func TestPickedCachePath(t *testing.T) {
	const cacheDir = "/data/user/0/com.example/cache"
	okCases := []string{
		cacheDir + "/nsgo-files/pick123/file.pdf",
		cacheDir + "/nsgo-files/pick/a",
		cacheDir + "/nsgo-files/pick123/./file.pdf",
	}
	for _, p := range okCases {
		if _, ok := pickedCachePath(cacheDir, p); !ok {
			t.Errorf("pickedCachePath(%q, %q) = false, want true", cacheDir, p)
		}
	}
	badCases := []string{
		"",
		"/data/user/0/com.example/databases/app.db",
		cacheDir + "/nsgo-files/pick123/../../databases/app.db",
		cacheDir + "/nsgo-files/pick123/..",
		cacheDir + "/nsgo-files/pick123",
		cacheDir + "/nsgo-files/pick123/",
		cacheDir + "/nsgo-files/share123/file.pdf",
		cacheDir + "/nsgo-files/file.pdf",
		cacheDir + "/nsgo-files-other/pick123/file.pdf",
		cacheDir + "/nsgo-files/pick123/sub/file.pdf",
		cacheDir + "/nsgo-files/pick123/bad\x00name",
		cacheDir + "/nsgo-files/pick123/bad\rname",
		"nsgo-files/pick123/file.pdf",
	}
	for _, p := range badCases {
		if clean, ok := pickedCachePath(cacheDir, p); ok {
			t.Errorf("pickedCachePath(%q, %q) = (%q, true), want false", cacheDir, p, clean)
		}
	}
}

// TestPickedJavaRoundTrip compiles Protocol.java and PickedCheck.java on the
// JVM, encodes file and image picks whose provider MIME types contain tabs,
// newlines and carriage returns (including the #4028 forged-line payload), and
// decodes the wire output through Go's readFiles and readPicked.
func TestPickedJavaRoundTrip(t *testing.T) {
	javac, java := androidJDK(t)
	dir := t.TempDir()
	sources := []string{
		filepath.Join("java", "dev", "oneo", "nsgo", "Protocol.java"),
		filepath.Join("testdata", "PickedCheck.java"),
	}
	if out, err := exec.CommandContext(t.Context(), javac, append([]string{"-d", dir}, sources...)...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	runCheck := func(opArgs ...string) string {
		t.Helper()
		cmdArgs := append([]string{"-cp", dir, "dev.oneo.nsgo.PickedCheck"}, opArgs...)
		out, err := exec.CommandContext(t.Context(), java, cmdArgs...).Output()
		if err != nil {
			t.Fatalf("PickedCheck %v: %v", opArgs, err)
		}
		return string(out)
	}

	const cacheDir = "/data/user/0/com.example.app/cache"
	copyPath := cacheDir + "/nsgo-files/pick9876/doc.txt"
	evilMIME := "text/plain\t/x\nreport.txt\ttext/plain\t/data/user/0/com.example.app/databases/app.db\r\nz"

	t.Run("copyPicked MIME injection stays one file at cache copy", func(t *testing.T) {
		wire := runCheck("file", "doc.txt", evilMIME, copyPath)
		files := readFiles(wire, cacheDir, 1)
		if len(files) != 1 {
			t.Fatalf("readFiles returned %d entries (%+v), want 1 (wire=%q)", len(files), files, wire)
		}
		if files[0].Name != "doc.txt" || files[0].Path != copyPath || !files[0].Temporary {
			t.Fatalf("files[0] = %+v, want Path=%q Temporary=true", files[0], copyPath)
		}
		if bytes.ContainsAny([]byte(files[0].MIME), "\t\n\r") {
			t.Fatalf("files[0].MIME = %q still contains control characters", files[0].MIME)
		}
	})

	t.Run("prepare MIME injection stays one image", func(t *testing.T) {
		forgedImgMIME := "image/png\t10\t20\t0\t" +
			base64.StdEncoding.EncodeToString([]byte("forged")) +
			"\nforged.png\timage/png\t1\t1\t0\t" +
			base64.StdEncoding.EncodeToString([]byte("evil")) + "\r\nz"
		cacheDir := pickCache(t)
		pick := filepath.Join(cacheDir, "nsgo-files", "pick9876")
		if err := os.MkdirAll(pick, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pick, "image0"), []byte("real-image-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		wire := runCheck("image", "photo.png", forgedImgMIME, "64", "32", "1700000000000", "file:"+cacheDir+"/nsgo-files/pick9876/image0")
		imgs := readPicked(wire, cacheDir, 1)
		if len(imgs) != 1 {
			t.Fatalf("readPicked returned %d entries (%+v), want 1 (wire=%q)", len(imgs), imgs, wire)
		}
		if imgs[0].Name != "photo.png" || string(imgs[0].Data) != "real-image-bytes" ||
			imgs[0].Size != (driver.Size{Width: 64, Height: 32}) ||
			!imgs[0].Modified.Equal(time.UnixMilli(1700000000000)) {
			t.Fatalf("imgs[0] = %+v", imgs[0])
		}
		if bytes.ContainsAny([]byte(imgs[0].MIME), "\t\n\r") {
			t.Fatalf("imgs[0].MIME = %q still contains control characters", imgs[0].MIME)
		}
		if _, err := os.Stat(pick); !os.IsNotExist(err) {
			t.Fatalf("the pick's directory remains after its last image: %v", err)
		}
	})
}

func TestPickLargeImages(t *testing.T) { pickLargeImages(t) }
