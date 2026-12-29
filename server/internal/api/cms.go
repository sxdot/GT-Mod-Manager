package api

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"gtmodmanager/server/internal/database"
)

//go:embed cms_page.html
var cmsPage []byte

type CMSAPI struct {
	Auth           *AuthAPI
	DiscordEnabled bool
	DataDir        string // where deleted mods' files are removed from
}

func (a *CMSAPI) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/event-notifications", a.eventNotifications)
	mux.HandleFunc("POST /api/v1/admin/event-notifications/{id}/retry", a.retryEventNotification)
	mux.HandleFunc("GET /admin/catalog", a.page)
	mux.HandleFunc("GET /api/v1/admin/events", a.eventList)
	mux.HandleFunc("GET /api/v1/admin/events/{id}", a.eventDetail)
	mux.HandleFunc("POST /api/v1/admin/events", a.eventSave)
	mux.HandleFunc("PUT /api/v1/admin/events/{id}", a.eventSave)
	mux.HandleFunc("DELETE /api/v1/admin/events/{id}", a.eventRemove)
	mux.HandleFunc("GET /api/v1/categories", a.categories)
	mux.HandleFunc("GET /api/v1/catalog/filters", a.catalogFilters)
	mux.HandleFunc("GET /api/v1/admin/catalog", a.list)
	mux.HandleFunc("GET /api/v1/admin/catalog/{id}", a.detail)
	mux.HandleFunc("PUT /api/v1/admin/catalog/{id}", a.save)
	mux.HandleFunc("DELETE /api/v1/admin/catalog/{id}", a.remove)
	mux.HandleFunc("POST /api/v1/admin/categories", a.saveCategory)
	mux.HandleFunc("PUT /api/v1/admin/categories/{slug}", a.saveCategory)
	mux.HandleFunc("GET /api/v1/admin/catalog-history", a.history)
}
func (a *CMSAPI) admin(w http.ResponseWriter, r *http.Request) *database.User {
	u := a.Auth.requireSession(w, r)
	if u == nil {
		return nil
	}
	if u.Role != "admin" {
		fail(w, 403, "Administrator access required")
		return nil
	}
	w.Header().Set("Cache-Control", "no-store")
	return u
}
func (a *CMSAPI) page(w http.ResponseWriter, r *http.Request) {
	if (&AnalyticsAPI{Auth: a.Auth}).pageAdmin(r) == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Write(cmsPage)
}
func (a *CMSAPI) mutation(w http.ResponseWriter, r *http.Request, v any) bool {
	if a.Auth.PublicURL == "" || r.Header.Get("Origin") != a.Auth.PublicURL || r.Header.Get("X-GTMods-CMS") != "1" {
		fail(w, 403, "Invalid request origin")
		return false
	}
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "Content-Type must be application/json")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid editor data")
		return false
	}
	return true
}
func (a *CMSAPI) categories(w http.ResponseWriter, r *http.Request) {
	c, err := database.Categories(r.Context(), a.Auth.DB)
	if err != nil {
		fail(w, 500, "Could not load categories")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	respond(w, 200, c)
}

// catalogFilterCategory is a category with the makes it expands into (Cars only).
type catalogFilterCategory struct {
	database.Category
	Makes []database.Make `json:"makes,omitempty"`
}

// catalogFilters is the website's sidebar for the app: categories (Cars with its makes), then collections with theirs.
func (a *CMSAPI) catalogFilters(w http.ResponseWriter, r *http.Request) {
	categories, err := database.Categories(r.Context(), a.Auth.DB)
	if err != nil {
		fail(w, 500, "Could not load categories")
		return
	}
	carMakes, err := database.CarMakes(r.Context(), a.Auth.DB)
	if err != nil {
		fail(w, 500, "Could not load makes")
		return
	}
	collections, err := database.Collections(r.Context(), a.Auth.DB)
	if err != nil {
		fail(w, 500, "Could not load collections")
		return
	}
	out := struct {
		Categories  []catalogFilterCategory `json:"categories"`
		Collections []database.Collection   `json:"collections"`
		// Games with categories of their own, which the lists above leave out (older apps show those for every game).
		Games map[string][]database.Category `json:"games"`
	}{Categories: []catalogFilterCategory{}, Collections: collections, Games: map[string][]database.Category{}}
	for _, c := range categories {
		if !c.Active && c.ModCount == 0 {
			continue // hidden on the website too
		}
		if c.In(database.GameTT) {
			out.Games[database.GameTT] = append(out.Games[database.GameTT], c)
		}
		if !c.In(database.GameGT4) {
			continue
		}
		entry := catalogFilterCategory{Category: c}
		if c.Slug == "cars" {
			entry.Makes = carMakes
		}
		out.Categories = append(out.Categories, entry)
	}
	w.Header().Set("Cache-Control", "no-cache")
	respond(w, 200, out)
}

type cmsVersion struct {
	ID        int64  `json:"id"`
	Version   string `json:"version"`
	Changelog string `json:"changelog"`
	License   string `json:"license"`
	Status    string `json:"status"`
	Filename  string `json:"filename"`
	Size      int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	PCSX2     bool   `json:"pcsx2"`
}
type cmsMod struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Slug        string       `json:"slug"`
	Game        string       `json:"game"`
	Category    string       `json:"category"`
	Description string       `json:"description"`
	Status      string       `json:"status"`
	Owner       string       `json:"owner"`
	Hidden      bool         `json:"hidden"`
	Revision    int64        `json:"revision"`
	Versions    []cmsVersion `json:"versions"`
}

const cmsSelect = `SELECT m.id,m.name,m.slug,m.game,m.category,m.description,m.status,u.username,COALESCE(e.hidden,0),COALESCE(e.revision,0) FROM mods m JOIN users u ON u.id=m.user_id LEFT JOIN mod_editor_state e ON e.mod_id=m.id `

func (a *CMSAPI) list(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	q := r.URL.Query().Get("q")
	if len(q) > 240 {
		fail(w, 400, "Search is too long")
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	rows, err := a.Auth.DB.QueryContext(r.Context(), cmsSelect+`WHERE m.id>? AND (?='' OR instr(lower(m.name||' '||m.slug||' '||m.description),lower(?))>0) ORDER BY m.id LIMIT 51`, after, q, q)
	if err != nil {
		fail(w, 500, "Could not load catalog")
		return
	}
	defer rows.Close()
	items := []cmsMod{}
	for rows.Next() {
		var m cmsMod
		if err := rows.Scan(&m.ID, &m.Name, &m.Slug, &m.Game, &m.Category, &m.Description, &m.Status, &m.Owner, &m.Hidden, &m.Revision); err != nil {
			fail(w, 500, "Could not load catalog")
			return
		}
		items = append(items, m)
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load catalog")
		return
	}
	var next int64
	if len(items) > 50 {
		items = items[:50]
		next = items[49].ID
	}
	respond(w, 200, map[string]any{"mods": items, "next": next})
}
func loadCMSMod(db *sql.DB, r *http.Request, id int64) (cmsMod, error) {
	var m cmsMod
	err := db.QueryRowContext(r.Context(), cmsSelect+`WHERE m.id=?`, id).Scan(&m.ID, &m.Name, &m.Slug, &m.Game, &m.Category, &m.Description, &m.Status, &m.Owner, &m.Hidden, &m.Revision)
	if err != nil {
		return m, err
	}
	rows, err := db.QueryContext(r.Context(), `SELECT v.id,v.version,v.changelog,COALESCE(p.license,''),v.status,v.filename,v.size_bytes,v.sha256,x.version_id IS NOT NULL FROM mod_versions v LEFT JOIN version_presentation p ON p.version_id=v.id LEFT JOIN version_pcsx2 x ON x.version_id=v.id WHERE v.mod_id=? ORDER BY v.id DESC`, id)
	if err != nil {
		return m, err
	}
	defer rows.Close()
	m.Versions = []cmsVersion{}
	for rows.Next() {
		var v cmsVersion
		if err := rows.Scan(&v.ID, &v.Version, &v.Changelog, &v.License, &v.Status, &v.Filename, &v.Size, &v.SHA256, &v.PCSX2); err != nil {
			return m, err
		}
		m.Versions = append(m.Versions, v)
	}
	return m, rows.Err()
}
func (a *CMSAPI) detail(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m, err := loadCMSMod(a.Auth.DB, r, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Mod not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	respond(w, 200, m)
}
func validText(s string, max int, multiline bool) bool {
	return len(s) <= max && strings.IndexFunc(s, func(ch rune) bool {
		return unicode.IsControl(ch) && (!multiline || (ch != '\n' && ch != '\t' && ch != '\r'))
	}) < 0
}
func audit(tx *sql.Tx, admin int64, entity, key string, before, after any) error {
	b, err := json.Marshal(before)
	if err != nil {
		return err
	}
	v, err := json.Marshal(after)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO catalog_audit(admin_id,entity,entity_key,before_json,after_json) VALUES(?,?,?,?,?)`, admin, entity, key, string(b), string(v))
	return err
}
func (a *CMSAPI) save(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Category    string `json:"category"`
		Hidden      bool   `json:"hidden"`
		Revision    int64  `json:"revision"`
		Versions    []struct {
			ID        int64  `json:"id"`
			Version   string `json:"version"`
			Changelog string `json:"changelog"`
			License   string `json:"license"`
		} `json:"versions"`
	}
	if !a.mutation(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 2 || !validText(req.Name, 120, false) || !validText(req.Description, 8000, true) || len(req.Versions) > 500 {
		fail(w, 400, "Check the title, description and version limits")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	before, err := loadCMSMod(a.Auth.DB, r, id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Mod not found")
		return
	}
	if err != nil {
		fail(w, 500, "Could not load mod")
		return
	}
	known := map[int64]bool{}
	for _, v := range before.Versions {
		known[v.ID] = true
	}
	if len(req.Versions) != len(before.Versions) {
		fail(w, 409, "The versions changed. Reload the mod before saving")
		return
	}
	seen := map[string]bool{}
	for _, v := range req.Versions {
		if !known[v.ID] || !uploadVersionPattern.MatchString(v.Version) || seen[v.Version] || !validText(v.Changelog, 4000, true) || !validText(v.License, 160, false) {
			fail(w, 400, "Invalid or duplicate version metadata")
			return
		}
		delete(known, v.ID)
		seen[v.Version] = true
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start edit")
		return
	}
	defer tx.Rollback()
	var valid bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM mod_categories WHERE slug=? AND (active=1 OR slug=?))`, req.Category, before.Category).Scan(&valid)
	if err != nil || !valid || req.Category != before.Category && !database.CategoryInGame(req.Category, before.Game) {
		fail(w, 400, "Choose an active category of the mod's game")
		return
	}
	_, err = tx.Exec(`INSERT OR IGNORE INTO mod_editor_state(mod_id) VALUES(?)`, id)
	if err != nil {
		fail(w, 500, "Could not start edit")
		return
	}
	result, err := tx.Exec(`UPDATE mod_editor_state SET revision=revision+1,hidden=? WHERE mod_id=? AND revision=?`, req.Hidden, id, req.Revision)
	if err != nil {
		fail(w, 500, "Could not update mod")
		return
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		fail(w, 409, "This mod was edited elsewhere. Reload before saving")
		return
	}
	// Ensure a concurrent upload cannot silently disappear from this full version edit.
	var count int
	err = tx.QueryRow(`SELECT COUNT(*) FROM mod_versions WHERE mod_id=?`, id).Scan(&count)
	if err != nil || count != len(req.Versions) {
		fail(w, 409, "The versions changed. Reload before saving")
		return
	}
	_, err = tx.Exec(`UPDATE mods SET name=?,description=?,category=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, req.Name, req.Description, req.Category, id)
	if err != nil {
		fail(w, 500, "Could not update mod")
		return
	}
	// Move labels temporarily so swapping two existing version labels is valid and atomic.
	for _, v := range req.Versions {
		if _, err = tx.Exec(`UPDATE mod_versions SET version=? WHERE id=? AND mod_id=?`, "@cms-edit-"+strconv.FormatInt(v.ID, 10)+"-"+strconv.FormatInt(req.Revision, 10), v.ID, id); err != nil {
			fail(w, 409, "Version labels conflict")
			return
		}
	}
	for _, v := range req.Versions {
		if _, err = tx.Exec(`UPDATE mod_versions SET version=?,changelog=? WHERE id=? AND mod_id=?`, v.Version, v.Changelog, v.ID, id); err != nil {
			fail(w, 409, "Version labels conflict")
			return
		}
		if _, err = tx.Exec(`INSERT INTO version_presentation(version_id,license) VALUES(?,?) ON CONFLICT(version_id) DO UPDATE SET license=excluded.license`, v.ID, v.License); err != nil {
			fail(w, 500, "Could not save version details")
			return
		}
	}
	if err = audit(tx, user.ID, "mod", strconv.FormatInt(id, 10), before, req); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not save edit")
		return
	}
	respond(w, 200, map[string]any{"id": id, "revision": req.Revision + 1})
}
func (a *CMSAPI) saveCategory(w http.ResponseWriter, r *http.Request) {
	user := a.admin(w, r)
	if user == nil {
		return
	}
	var c database.Category
	if !a.mutation(w, r, &c) {
		return
	}
	c.Label = strings.TrimSpace(c.Label)
	if !uploadSlugPattern.MatchString(c.Slug) || len(c.Slug) > 32 || len(c.Label) < 1 || !validText(c.Label, 80, false) || c.SortOrder < 0 || c.SortOrder > 10000 {
		fail(w, 400, "Invalid category key, label or order")
		return
	}
	create := r.Method == http.MethodPost
	if !create && r.PathValue("slug") != c.Slug {
		fail(w, 400, "Category keys cannot change")
		return
	}
	tx, err := a.Auth.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "Could not start category edit")
		return
	}
	defer tx.Rollback()
	var before database.Category
	if create {
		_, err = tx.Exec(`INSERT INTO mod_categories(slug,label,sort_order,active) VALUES(?,?,?,?)`, c.Slug, c.Label, c.SortOrder, c.Active)
	} else {
		err = tx.QueryRow(`SELECT slug,label,sort_order,active,revision FROM mod_categories WHERE slug=?`, c.Slug).Scan(&before.Slug, &before.Label, &before.SortOrder, &before.Active, &before.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "Category not found")
			return
		}
		if err != nil {
			fail(w, 500, "Could not load category")
			return
		}
		var result sql.Result
		result, err = tx.Exec(`UPDATE mod_categories SET label=?,sort_order=?,active=?,revision=revision+1 WHERE slug=? AND revision=?`, c.Label, c.SortOrder, c.Active, c.Slug, c.Revision)
		if err == nil {
			n, _ := result.RowsAffected()
			if n != 1 {
				fail(w, 409, "Category was edited elsewhere. Reload first")
				return
			}
		}
	}
	if err != nil {
		fail(w, 409, "Category key already exists or conflicts")
		return
	}
	if err = audit(tx, user.ID, "category", c.Slug, before, c); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, 500, "Could not save category")
		return
	}
	respond(w, 200, map[string]bool{"saved": true})
}
func (a *CMSAPI) history(w http.ResponseWriter, r *http.Request) {
	if a.admin(w, r) == nil {
		return
	}
	entity, key := r.URL.Query().Get("entity"), r.URL.Query().Get("key")
	if (entity != "mod" && entity != "category" && entity != "event") || len(key) > 80 {
		fail(w, 400, "Choose a mod, category or event")
		return
	}
	rows, err := a.Auth.DB.QueryContext(r.Context(), `SELECT a.id,u.username,a.changed_at,a.before_json,a.after_json FROM catalog_audit a JOIN users u ON u.id=a.admin_id WHERE entity=? AND entity_key=? ORDER BY a.id DESC LIMIT 50`, entity, key)
	if err != nil {
		fail(w, 500, "Could not load history")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var who, when, before, after string
		if rows.Scan(&id, &who, &when, &before, &after) != nil {
			fail(w, 500, "Could not load history")
			return
		}
		out = append(out, map[string]any{"id": id, "admin": who, "time": when, "before": json.RawMessage(before), "after": json.RawMessage(after)})
	}
	if rows.Err() != nil {
		fail(w, 500, "Could not load history")
		return
	}
	respond(w, 200, out)
}
