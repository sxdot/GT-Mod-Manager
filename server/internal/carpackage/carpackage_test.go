package carpackage

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func archive(t *testing.T, files map[string]string) *zip.Reader {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(data))
	}
	w.Close()
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const ini = "; a car\r\n[Car]\r\nLabel = my_car ; its name\r\ndonor = nsx_r_02\r\n[model] ; bodies\r\nfile = models/b.glb\r\nnight = models/a.glb\r\neve=models/a.glb\r\n[dealer]\r\npicture = images/p.png\r\n"

func TestPackageBytes(t *testing.T) {
	found := Find(archive(t, map[string]string{
		"my_car/mod.ini": "[mod]\n", "my_car/cars/x.ini": ini, "my_car/models/b.glb": "BB", "my_car/models/a.glb": "A",
		"my_car/images/p.png": "PPP", "my_car/images/unused.png": "U",
	}))
	if len(found) != 1 || found[0].Label != "my_car" {
		t.Fatalf("found %v", found)
	}
	want := "GT3PKG1\x00\x06my_car\x04" + "\x0fcars/my_car.ini" + string([]byte{byte(len(ini)), 0, 0, 0}) + ini +
		"\x0cimages/p.png\x03\x00\x00\x00PPP" + "\x0cmodels/a.glb\x01\x00\x00\x00A" + "\x0cmodels/b.glb\x02\x00\x00\x00BB"
	var got bytes.Buffer
	if err := found[0].Write(&got); err != nil {
		t.Fatal(err)
	}
	if got.String() != want || found[0].Size != int64(len(want)) {
		t.Fatalf("got %q (size %d)\nwant %q", got.String(), found[0].Size, want)
	}
	sum := sha256.Sum256([]byte(want))
	if h, err := found[0].SHA256(); err != nil || h != hex.EncodeToString(sum[:]) {
		t.Fatal(h, err)
	}
}

func TestLeftOut(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"a file missing":       {"m/cars/a.ini": "[car]\nlabel=a\n[model]\nfile=models/a.glb"},
		"exported from a disc": {"m/cars/a.ini": "[car]\nlabel=a\nrecords=a.rec"},
		"outside its folder":   {"m/cars/a.ini": "[car]\nlabel=a\n[dealer]\nlogo=../a.png", "a.png": "x"},
		"another file type":    {"m/cars/a.ini": "[car]\nlabel=a\n[dealer]\nlogo=a.exe", "m/a.exe": "x"},
		"no label":             {"m/cars/a.ini": "[car]\n"},
		"not a car's folder":   {"m/makers/a.ini": "[car]\nlabel=a"},
	} {
		if found := Find(archive(t, files)); len(found) != 0 {
			t.Errorf("%s: found %d", name, len(found))
		}
	}
}
