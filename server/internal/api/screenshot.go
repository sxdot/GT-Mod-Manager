package api

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"
)

const maxScreenshotSize int64 = 4 << 20
const maxScreenshotPixels = 4096 * 2160

type boundedImageWriter struct {
	writer io.Writer
	left   int64
}

func (w *boundedImageWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.left {
		return 0, fmt.Errorf("encoded screenshot exceeds size limit")
	}
	n, err := w.writer.Write(data)
	w.left -= int64(n)
	return n, err
}

func readScreenshot(body io.Reader, size int64) (image.Image, error) {
	data := make([]byte, size)
	if _, err := io.ReadFull(body, data); err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, fmt.Errorf("invalid screenshot image")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 ||
		cfg.Height > 4096 || cfg.Width > maxScreenshotPixels/cfg.Height {
		return nil, fmt.Errorf("screenshot dimensions exceed limit")
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	return picture, err
}

// findScreenshot looks up a version's picture that the visitor may see. It answers the request itself when it returns false.
func (a *DownloadAPI) findScreenshot(w http.ResponseWriter, r *http.Request, pending bool) (key string, size int64, ok bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	query := `
		SELECT p.screenshot_path, p.screenshot_size, m.user_id,
		       EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)
		FROM version_presentation p
		JOIN mod_versions v ON v.id = p.version_id
		JOIN mods m ON m.id = v.mod_id
		WHERE v.id = ? AND p.screenshot_path IS NOT NULL
	`
	if pending {
		query += " AND v.status = 'pending'"
	} else {
		query += " AND v.status = 'approved' AND m.status = 'approved'"
	}
	var owner int64
	var private bool
	err = a.DB.QueryRowContext(r.Context(), query, id).Scan(&key, &size, &owner, &private)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("Lookup screenshot %d: %v", id, err)
		fail(w, 500, "Unable to look up screenshot")
		return
	}
	if !pending && private && !a.canSeePrivate(r, owner) {
		http.NotFound(w, r)
		return
	}
	return key, size, true
}

func (a *DownloadAPI) screenshot(w http.ResponseWriter, r *http.Request, pending bool) {
	key, size, ok := a.findScreenshot(w, r, pending)
	if !ok {
		return
	}
	file, err := openStoredArchive(a.DataDir, key, size)
	if err != nil {
		log.Printf("Open screenshot %s: %v", key, err)
		fail(w, 503, "Screenshot unavailable")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "screenshot.jpg", time.Time{}, file)
}

func stageScreenshot(body io.Reader, size int64, uploadDir string) (string, int64, error) {
	picture, err := readScreenshot(body, size)
	if err != nil {
		return "", 0, err
	}
	file, err := os.CreateTemp(uploadDir, "upload-*.jpg")
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	writer := &boundedImageWriter{writer: file, left: maxScreenshotSize}
	if err := jpeg.Encode(writer, picture, &jpeg.Options{Quality: 88}); err != nil {
		os.Remove(file.Name())
		return "", 0, err
	}
	if err := file.Sync(); err != nil {
		os.Remove(file.Name())
		return "", 0, err
	}
	if err := file.Close(); err != nil {
		os.Remove(file.Name())
		return "", 0, err
	}
	return file.Name(), maxScreenshotSize - writer.left, nil
}
