package agentupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func buildTestZipArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestApplyWindowsZipUpdateOrder(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	newAgent := []byte("new-windows-agent-binary")
	newHelper := []byte("new-windows-helper-binary")
	zipBytes := buildTestZipArchive(t, map[string][]byte{
		"theatropolis-agent.exe":         newAgent,
		"theatropolis-update-helper.exe": newHelper,
	})
	zipDigest := sha256.Sum256(zipBytes)
	manifest := []byte(hex.EncodeToString(zipDigest[:]) + "  theatropolis_windows_amd64.zip\n")
	manifestDigest := sha256.Sum256(manifest)
	signature, err := rsa.SignPSS(
		rand.Reader,
		privateKey,
		crypto.SHA256,
		manifestDigest[:],
		&rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash},
	)
	if err != nil {
		t.Fatalf("sign manifest: %v", err)
	}

	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	installDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agentPath := filepath.Join(installDir, "theatropolis-agent.exe")
	helperPath := filepath.Join(installDir, "theatropolis-update-helper.exe")
	if err := os.WriteFile(agentPath, []byte("old-agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helperPath, []byte("old-helper"), 0o755); err != nil {
		t.Fatal(err)
	}

	scheduler, err := NewScheduler(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	triggered := false
	scheduler.OnScheduled = func() { triggered = true }
	if err := scheduler.Schedule("win_req_0123456789abcdef", "v0.8.0"); err != nil {
		t.Fatal(err)
	}
	if !triggered {
		t.Fatal("expected OnScheduled callback to run")
	}

	var steps []string
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/masterauguste/theatropolis/releases/download/v0.8.0/checksums.txt":
				return okResponse(manifest), nil
			case "/masterauguste/theatropolis/releases/download/v0.8.0/checksums.txt.sig":
				return okResponse(signature), nil
			case "/masterauguste/theatropolis/releases/download/v0.8.0/theatropolis_windows_amd64.zip":
				steps = append(steps, "downloaded")
				return okResponse(zipBytes), nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
		}),
	}

	err = Apply(context.Background(), ApplyOptions{
		StateDirectory:    stateDir,
		InstallPath:       agentPath,
		HelperInstallPath: helperPath,
		Component:         "agent",
		OperatingSystem:   "windows",
		Architecture:      "amd64",
		RunningVersion:    "v0.7.7",
		HTTPClient:        client,
		ReleasePublicKey:  pubPEM,
		BeforeReplace: func(context.Context) error {
			steps = append(steps, "before_replace")
			return nil
		},
		Restart: func(context.Context) error {
			steps = append(steps, "restart")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if len(steps) != 3 || steps[0] != "downloaded" || steps[1] != "before_replace" || steps[2] != "restart" {
		t.Fatalf("unexpected step order: %v", steps)
	}
	gotAgent, err := os.ReadFile(agentPath)
	if err != nil || !bytes.Equal(gotAgent, newAgent) {
		t.Fatalf("installed agent mismatch: %q, err=%v", gotAgent, err)
	}
	gotHelper, err := os.ReadFile(helperPath)
	if err != nil || !bytes.Equal(gotHelper, newHelper) {
		t.Fatalf("installed helper mismatch: %q, err=%v", gotHelper, err)
	}
	result, exists, err := scheduler.LoadResult()
	if err != nil || !exists || result.Status != "applied" || result.RunningVersion != "v0.8.0" {
		t.Fatalf("unexpected result: exists=%v err=%v result=%+v", exists, err, result)
	}
}

func okResponse(body []byte) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(bytes.NewReader(body)),
	}
}
