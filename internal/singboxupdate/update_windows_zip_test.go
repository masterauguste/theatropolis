package singboxupdate

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestExtractZipArchive(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string][]byte{
		"sing-box-1.14.12-theatropolis.5-windows-amd64/sing-box.exe":  []byte("fake-sing-box-pe"),
		"sing-box-1.14.12-theatropolis.5-windows-amd64/libcronet.dll": []byte("fake-cronet-dll"),
		"sing-box-1.14.12-theatropolis.5-windows-amd64/LICENSE":       []byte("GPL"),
	}
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	bin, lib, err := extractZipArchive(buf.Bytes(), "1.14.12-theatropolis.5", "amd64")
	if err != nil {
		t.Fatalf("extractZipArchive failed: %v", err)
	}
	if string(bin) != "fake-sing-box-pe" || string(lib) != "fake-cronet-dll" {
		t.Fatalf("unexpected extracted contents: bin=%q lib=%q", bin, lib)
	}

	if _, _, err := extractZipArchive(buf.Bytes(), "1.14.12-theatropolis.4", "amd64"); err == nil {
		t.Fatal("expected mismatch version prefix to fail")
	}
}
