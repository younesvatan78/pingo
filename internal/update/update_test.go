package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// fakeGitHub serves a release like github.com does: latest/download redirects to the
// release's own download URL.
func fakeGitHub(t *testing.T, tag string, files map[string][]byte, key ed25519.PrivateKey) *httptest.Server {
	t.Helper()
	sums := ""
	for name, data := range files {
		h := sha256.Sum256(data)
		sums += fmt.Sprintf("%s  %s\n", hex.EncodeToString(h[:]), name)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(sums)))
	mux := http.NewServeMux()
	mux.HandleFunc("/"+Repo+"/releases/latest/download/", func(w http.ResponseWriter, r *http.Request) {
		name := filepath.Base(r.URL.Path)
		http.Redirect(w, r, "/"+Repo+"/releases/download/"+tag+"/"+name, http.StatusFound)
	})
	mux.HandleFunc("/"+Repo+"/releases/download/"+tag+"/", func(w http.ResponseWriter, r *http.Request) {
		switch name := filepath.Base(r.URL.Path); name {
		case "SHA256SUMS.txt":
			w.Write([]byte(sums))
		case "SHA256SUMS.txt.sig":
			w.Write([]byte(sig))
		default:
			data, ok := files[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(data)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestCheckAndDownload(t *testing.T) {
	pub, priv := keys(t)
	pkg := []byte("new package")
	srv := fakeGitHub(t, "v0.2.0", map[string][]byte{"pingo_0.2.0-1_amd64.deb": pkg, "PingoSetup-0.2.0.exe": []byte("exe")}, priv)
	c := &Checker{Client: srv.Client(), Base: srv.URL, Key: pub}

	r, err := c.Check(context.Background(), "0.1.0", KindDeb)
	if err != nil || r == nil {
		t.Fatalf("Check = %v, %v", r, err)
	}
	if r.Version != "0.2.0" || r.Asset != "pingo_0.2.0-1_amd64.deb" || r.Ready {
		t.Fatalf("release = %+v", r)
	}
	dir := t.TempDir()
	if err := c.Download(context.Background(), r, dir); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(r.Path())
	if !r.Ready || string(got) != string(pkg) {
		t.Fatalf("downloaded %q, ready=%v", got, r.Ready)
	}

	// Already up to date, or newer than the release: nothing.
	for _, cur := range []string{"0.2.0", "0.10.0"} {
		if r, err := c.Check(context.Background(), cur, KindDeb); r != nil || err != nil {
			t.Errorf("Check(%s) = %v, %v; want nothing", cur, r, err)
		}
	}
	// Development builds never update.
	if r, _ := c.Check(context.Background(), "dev", KindDeb); r != nil {
		t.Error("dev build offered an update")
	}
	// A tar.gz install is told about the release, with nothing to install.
	if r, _ := c.Check(context.Background(), "0.1.0", ""); r == nil || r.Asset != "" {
		t.Errorf("manual install: %+v", r)
	}
}

func TestRejectsWrongKey(t *testing.T) {
	_, priv := keys(t)
	other, _ := keys(t)
	srv := fakeGitHub(t, "v0.2.0", map[string][]byte{"PingoSetup-0.2.0.exe": []byte("exe")}, priv)
	c := &Checker{Client: srv.Client(), Base: srv.URL, Key: other}
	if r, err := c.Check(context.Background(), "0.1.0", KindWindows); err == nil || r != nil {
		t.Fatalf("signed by another key: got %v, %v", r, err)
	}
}

func TestRejectsTamperedFile(t *testing.T) {
	pub, priv := keys(t)
	srv := fakeGitHub(t, "v0.2.0", map[string][]byte{"PingoSetup-0.2.0.exe": []byte("exe")}, priv)
	c := &Checker{Client: srv.Client(), Base: srv.URL, Key: pub}
	r, err := c.Check(context.Background(), "0.1.0", KindWindows)
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	r.sha256 = hex.EncodeToString(make([]byte, 32)) // as if the file changed after signing
	if err := c.Download(context.Background(), r, t.TempDir()); err == nil || r.Ready {
		t.Fatal("accepted a file that does not match the signed checksum")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.2.0", "0.1.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.99", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
