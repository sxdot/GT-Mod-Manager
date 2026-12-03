package pcsx2

import (
	"archive/zip"
	"fmt"
	"path"
	"strings"
)

const Format = "pcsx2"

type Pack struct {
	Root          string
	IncludesDumps bool
}

func Inspect(files []*zip.File) (Pack, error) {
	roots := make(map[string]bool)
	dumps := make(map[string]bool)
	for _, file := range files {
		if file.FileInfo().IsDir() || !strings.EqualFold(path.Ext(file.Name), ".png") {
			continue
		}
		parts := strings.Split(file.Name, "/")
		for i, part := range parts[:len(parts)-1] {
			if part != "replacements" && part != "dumps" {
				continue
			}
			root := strings.Join(parts[:i], "/")
			if root != "" {
				root += "/"
			}
			if part == "replacements" {
				roots[root] = true
			} else {
				dumps[root] = true
			}
			break
		}
	}
	if len(roots) != 1 {
		return Pack{}, fmt.Errorf("use one PCSX2 pack per ZIP with PNG files under replacements/")
	}
	var result Pack
	for root := range roots {
		result = Pack{Root: root, IncludesDumps: dumps[root]}
	}
	return result, nil
}

func InspectZIP(filename string) (Pack, error) {
	reader, err := zip.OpenReader(filename)
	if err != nil {
		return Pack{}, err
	}
	defer reader.Close()
	return Inspect(reader.File)
}
