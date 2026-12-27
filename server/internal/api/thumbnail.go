package api

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"path"
	"sync"
	"time"
)

const (
	thumbnailSide = 240  // longest side, twice the size the list shows it at
	maxThumbnails = 4000 // about 10 KB each
)

// thumbnailCache keeps the small pictures in memory. A stored picture never changes: a new one gets a new key.
type thumbnailCache struct {
	making sync.Mutex // one large picture is decoded at a time
	mu     sync.Mutex
	images map[string][]byte
}

func (c *thumbnailCache) get(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.images[key]
}

func (c *thumbnailCache) load(key string, open func() (io.ReadCloser, error)) ([]byte, error) {
	if data := c.get(key); data != nil {
		return data, nil
	}
	c.making.Lock()
	defer c.making.Unlock()
	if data := c.get(key); data != nil { // made while this one waited
		return data, nil
	}
	file, err := open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	picture, err := jpeg.Decode(file)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrink(picture, thumbnailSide), &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.images == nil || len(c.images) >= maxThumbnails {
		c.images = map[string][]byte{}
	}
	c.images[key] = out.Bytes()
	return out.Bytes(), nil
}

// shrink scales a picture down until neither side is longer than side, averaging the pixels that fall together.
func shrink(picture image.Image, side int) image.Image {
	b := picture.Bounds()
	w, h := b.Dx(), b.Dy()
	longest := max(w, h)
	if longest <= side {
		return picture
	}
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Bounds(), picture, b.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, w*side/longest), max(1, h*side/longest)))
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	for y := range dh {
		y0, y1 := y*h/dh, (y+1)*h/dh
		for x := range dw {
			x0, x1 := x*w/dw, (x+1)*w/dw
			var red, green, blue, n int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride+x0*4 : sy*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					red, green, blue, n = red+int(row[i]), green+int(row[i+1]), blue+int(row[i+2]), n+1
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(red / n), uint8(green / n), uint8(blue / n), 255})
		}
	}
	return dst
}

func (a *DownloadAPI) thumbnail(w http.ResponseWriter, r *http.Request) {
	key, size, ok := a.findScreenshot(w, r, false)
	if !ok {
		return
	}
	data, err := a.thumbnails.load(key, func() (io.ReadCloser, error) { return openStoredArchive(a.DataDir, key, size) })
	if err != nil {
		log.Printf("Thumbnail of %s: %v", key, err)
		w.Header().Set("Cache-Control", "no-store")
		fail(w, 503, "Picture unavailable")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-cache") // kept, but checked each time: the picture can be replaced
	w.Header().Set("ETag", `"`+path.Base(key)+`"`)
	http.ServeContent(w, r, "thumbnail.jpg", time.Time{}, bytes.NewReader(data))
}
