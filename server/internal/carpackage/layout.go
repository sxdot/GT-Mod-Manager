package carpackage

import (
	"archive/zip"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
)

// Layout says where in its archive a package's files are, so that the package can be made from those pieces of an archive
// that is kept elsewhere, without looking for it again.
type Layout struct {
	Label string       `json:"label"`
	Parts []LayoutPart `json:"parts"`
}

type LayoutPart struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset"` // of the packed bytes in the archive
	Packed int64  `json:"packed"`
	Size   int64  `json:"size"`
	CRC32  uint32 `json:"crc32"`
	Method uint16 `json:"method"`
}

func (p *Package) Layout() (*Layout, error) {
	l := &Layout{Label: p.Label}
	for _, f := range p.parts {
		offset, err := f.file.DataOffset()
		if err != nil {
			return nil, err
		}
		if f.file.Method != zip.Store && f.file.Method != zip.Deflate {
			return nil, fmt.Errorf("%s: packed with method %d", f.path, f.file.Method)
		}
		l.Parts = append(l.Parts, LayoutPart{f.path, offset, int64(f.file.CompressedSize64), int64(f.file.UncompressedSize64), f.file.CRC32, f.file.Method})
	}
	return l, nil
}

// Write writes the package's bytes, the same as Package.Write. open gives a piece of the archive. Nothing is written when
// the first piece cannot be had.
func (l *Layout) Write(w io.Writer, open func(offset, size int64) (io.ReadCloser, error)) error {
	for i, part := range l.Parts {
		var piece io.ReadCloser = io.NopCloser(eof{})
		if part.Packed > 0 {
			var err error
			if piece, err = open(part.Offset, part.Packed); err != nil {
				return err
			}
		}
		err := l.writePart(w, i, piece)
		piece.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", part.Path, err)
		}
	}
	return nil
}

type eof struct{}

func (eof) Read([]byte) (int, error) { return 0, io.EOF }

func (l *Layout) writePart(w io.Writer, i int, piece io.Reader) error {
	part := l.Parts[i]
	var b []byte
	if i == 0 {
		b = append([]byte("GT3PKG1\x00"), byte(len(l.Label)))
		b = append(append(b, l.Label...), byte(len(l.Parts)))
	}
	b = append(append(b, byte(len(part.Path))), part.Path...)
	b = binary.LittleEndian.AppendUint32(b, uint32(part.Size))
	if _, err := w.Write(b); err != nil {
		return err
	}
	if part.Method == zip.Deflate {
		unpacked := flate.NewReader(piece)
		defer unpacked.Close()
		piece = unpacked
	}
	sum := crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(w, sum), io.LimitReader(piece, part.Size))
	if err == nil && (n != part.Size || sum.Sum32() != part.CRC32) {
		err = fmt.Errorf("differs from the archive's")
	}
	return err
}
