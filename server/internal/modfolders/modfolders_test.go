package modfolders

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"testing"
)

func find(t *testing.T, files ...string) string {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		f, err := w.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(files[i+1]))
	}
	w.Close()
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(Find(r))
	return string(out)
}

func TestFind(t *testing.T) {
	// The same folder and print as the game's test (tests/test_mod_store.cpp, store_match_print).
	const car = "[car]\nlabel = My_Car ; its name\n"
	got := find(t, "readme.txt", "x", "my car/mod.ini", "[mod]\nname = My car\nversion = 1.0 ; first\n", "my car/cars/a.ini", car,
		"my car/models/b.glb", "BB", "my car/.gtmods-store.json", "{}", "__MACOSX/my car/._x", "x", "wheels/MOD.INI", "[mod]\nname=W\n", "wheels/wheels/w.ini", "")
	want := `[{"id":"my_car","name":"My car","version":"1.0","print":"` + print1 + `","cars":["my_car"]},{"id":"wheels","name":"W","print":"` + printOf([]string{"wheels/w.ini\t0\n"}) + `"}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// The order in the mod.ini, and its version, are not the content.
	if again := find(t, "my_car/models/b.glb", "CC", "my_car/cars/a.ini", car, "my_car/mod.ini", "[mod]\nversion=2\npriority=4\n"); again !=
		`[{"id":"my_car","version":"2","print":"`+print1+`","cars":["my_car"]}]` {
		t.Errorf("got %s", again)
	}
}

const print1 = "2f73b0a09216338fcff634029f64ffb6"

func TestLayouts(t *testing.T) {
	for name, c := range map[string]struct {
		files []string
		want  string
	}{
		"a mod at the top":        {[]string{"mod.ini", "[mod]\nname=A", "files/a", "1"}, `[{"name":"A","print":"` + printOf([]string{"files/a\t1\n"}) + `"}]`},
		"without a mod.ini":       {[]string{"a/cars/x.ini", "[car]\nlabel=b"}, `[{"id":"a","print":"` + printOf([]string{"cars/x.ini\t13\n"}) + `","cars":["b"]}]`},
		"PCSX2's textures folder": {[]string{"textures/SCUS-97328/replacements/a.png", "1", "textures/SCUS-97328/dumps/b.png", "1"}, `[{"id":"SCUS-97328","print":"` + printOf([]string{"replacements/a.png\t1\n"}) + `"}]`},
		"not a mod":               {[]string{"a.txt", "1", "b/c.txt", "1"}, `null`},
	} {
		if got := find(t, c.files...); got != c.want {
			t.Errorf("%s: got %s\nwant %s", name, got, c.want)
		}
	}
}
