package media

import (
	"context"
	"io"
	"testing"
)

func TestLocalStoreRoundTripAndTraversal(t *testing.T) {
	st := &LocalStore{Dir: t.TempDir()}
	ctx := context.Background()
	if err := st.Put(ctx, "c1/2026/12/a.jpg", "image/jpeg", []byte("x")); err != nil {
		t.Fatal(err)
	}
	rc, err := st.Open(ctx, "c1/2026/12/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "x" {
		t.Fatalf("got %q", b)
	}
	if _, err := st.Open(ctx, "../../etc/passwd"); err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if _, err := st.Open(ctx, "missing.jpg"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestDetectTypeRejectsNonImages(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}
	if ct, ext, ok := DetectType(jpeg); !ok || ct != "image/jpeg" || ext != "jpg" {
		t.Fatalf("jpeg: %s %s %v", ct, ext, ok)
	}
	if _, _, ok := DetectType([]byte("<html><script>alert(1)</script>")); ok {
		t.Fatal("html must be rejected")
	}
}
