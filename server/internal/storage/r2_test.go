package storage

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// The example of Amazon's "Authenticating Requests: Using Query Parameters".
func TestPresign(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	link, err := presign("GET", "https://examplebucket.s3.amazonaws.com/test.txt", "us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", nil, at, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if want := "&X-Amz-Signature=aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"; !strings.HasSuffix(link, want) {
		t.Fatalf("got %s", link)
	}
}

func TestNewR2(t *testing.T) {
	const endpoint = "https://abc.r2.cloudflarestorage.com"
	if r, err := NewR2("", "", "", ""); r != nil || err != nil {
		t.Fatalf("without settings: %v %v", r, err)
	}
	for _, good := range []string{endpoint, endpoint + "/", endpoint + "/mods-bucket"} {
		r, err := NewR2(good, "mods-bucket", "id", "secret")
		if err != nil {
			t.Fatalf("%s: %v", good, err)
		}
		link, err := r.VisitorURL("mods/upload-1.zip", `attachment; filename="A b.zip"`)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(link)
		if err != nil || u.Path != "/mods-bucket/mods/upload-1.zip" || strings.Contains(link, "+") ||
			u.Query().Get("response-content-disposition") != `attachment; filename="A b.zip"` || strings.Contains(link, "secret") {
			t.Fatalf("got %s: %v", link, err)
		}
	}
	for _, bad := range [][4]string{
		{endpoint, "mods-bucket", "id", ""}, {"http://abc.example", "mods-bucket", "id", "secret"},
		{endpoint + "/other", "mods-bucket", "id", "secret"}, {endpoint, "Bad/Bucket", "id", "secret"},
	} {
		if _, err := NewR2(bad[0], bad[1], bad[2], bad[3]); err == nil {
			t.Errorf("%v was accepted", bad[:2])
		}
	}
	r, _ := NewR2(endpoint, "mods-bucket", "id", "secret")
	for _, key := range []string{"mods/../x", "uploads/a.zip", "mods/", "mods/a/b", "mods/a b"} {
		if _, err := r.VisitorURL(key, ""); err == nil {
			t.Errorf("%q was accepted", key)
		}
	}
}
