package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"regexp"

	"modernc.org/sqlite"
)

// Make is a car manufacturer the website groups mods under. Mods are matched
// to a make by name, so new uploads are grouped without any admin step.
type Make struct {
	Slug     string `json:"slug"`
	Label    string `json:"label"`
	ModCount int64  `json:"mod_count"`
	pattern  *regexp.Regexp
}

func makeRule(slug, label, pattern string) Make {
	return Make{Slug: slug, Label: label, pattern: regexp.MustCompile(`(?i)\b(?:` + pattern + `)\b`)}
}

// makeRules lists makes with the model names and tuners that stand for them.
// The earliest match in a mod's name wins; on a tie, the earlier rule wins.
var makeRules = []Make{
	makeRule("alfa-romeo", "Alfa Romeo", `alfa romeo|alfa`),
	makeRule("audi", "Audi", `audi`),
	makeRule("bmw", "BMW", `bmw`),
	makeRule("buick", "Buick", `buick`),
	makeRule("chevrolet", "Chevrolet", `chevrolet|chevy|corvette|camaro|impala|lumina`),
	makeRule("citroen", "Citroën", `citroen|citroën`),
	makeRule("daihatsu", "Daihatsu", `daihatsu`),
	makeRule("de-tomaso", "De Tomaso", `de tomaso|pantera`),
	makeRule("dodge", "Dodge", `dodge|viper|challenger`),
	makeRule("ferrari", "Ferrari", `ferrari|f40|f50|288 gto`),
	makeRule("ford", "Ford", `ford|fpv|roush|mustang|falcon|escort`),
	makeRule("holden", "Holden", `holden|hsv|commodore|maloo`),
	makeRule("honda", "Honda", `honda|acty`),
	makeRule("hyundai", "Hyundai", `hyundai`),
	makeRule("jaguar", "Jaguar", `jaguar`),
	makeRule("lamborghini", "Lamborghini", `lamborghini`),
	makeRule("lancia", "Lancia", `lancia`),
	makeRule("lister", "Lister", `lister`),
	makeRule("lotus", "Lotus", `lotus`),
	makeRule("mazda", "Mazda", `mazda|eunos|re amemiya|rx-?7|787b`),
	makeRule("mclaren", "McLaren", `mclaren`),
	makeRule("mercedes-benz", "Mercedes-Benz", `mercedes|clk gtr|clr|sls`),
	makeRule("mitsubishi", "Mitsubishi", `mitsubishi|lancer`),
	makeRule("nissan", "Nissan", `nissan|nismo|skyline`),
	makeRule("opel", "Opel", `opel`),
	makeRule("peugeot", "Peugeot", `peugeot`),
	makeRule("plymouth", "Plymouth", `plymouth|superbird`),
	makeRule("porsche", "Porsche", `porsche`),
	makeRule("renault", "Renault", `renault`),
	makeRule("ruf", "RUF", `ruf`),
	makeRule("subaru", "Subaru", `subaru|impreza`),
	makeRule("toyota", "Toyota", `toyota|camry|supra|celica|corolla`),
	makeRule("volkswagen", "Volkswagen", `volkswagen|vw`),
	makeRule("volvo", "Volvo", `volvo`),
}

var rebadgedPattern = regexp.MustCompile(`(?i)\bgt4 rebadged\b`)

// Collection groups mods that came from one source mod.
type Collection struct {
	Slug     string `json:"slug"`
	Label    string `json:"label"`
	ModCount int64  `json:"mod_count"`
	Makes    []Make `json:"makes"`
}

const RebadgedCollection = "gt4-rebadged"

// ModMake returns the make slug for a mod name, or "" when none matches.
func ModMake(name string) string {
	best, at := "", -1
	for _, rule := range makeRules {
		if loc := rule.pattern.FindStringIndex(name); loc != nil && (at < 0 || loc[0] < at) {
			best, at = rule.Slug, loc[0]
		}
	}
	return best
}

// ModCollection returns the collection slug for a mod name, or "".
func ModCollection(name string) string {
	if rebadgedPattern.MatchString(name) {
		return RebadgedCollection
	}
	return ""
}

func init() {
	text := func(f func(string) string) func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			name, _ := args[0].(string)
			return f(name), nil
		}
	}
	sqlite.MustRegisterDeterministicScalarFunction("gtmods_make", 1, text(ModMake))
	sqlite.MustRegisterDeterministicScalarFunction("gtmods_collection", 1, text(ModCollection))
}

const publicModFilter = `m.status = 'approved' AND NOT EXISTS(SELECT 1 FROM mod_editor_state e WHERE e.mod_id=m.id AND e.hidden=1)
		  AND EXISTS(SELECT 1 FROM mod_versions v WHERE v.mod_id=m.id AND v.status='approved')`

func groupCounts(ctx context.Context, db *sql.DB, fn, where string, args ...any) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+fn+`(m.name) g, COUNT(*) FROM mods m WHERE `+publicModFilter+` AND `+where+` GROUP BY g`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var slug string
		var n int64
		if err := rows.Scan(&slug, &n); err != nil {
			return nil, err
		}
		counts[slug] = n
	}
	return counts, rows.Err()
}

// CarMakes returns the makes of public Cars mods outside any collection, alphabetically.
func CarMakes(ctx context.Context, db *sql.DB) ([]Make, error) {
	return makes(ctx, db, `m.category = 'cars' AND gtmods_collection(m.name) = ''`)
}

// CollectionMakes returns the makes of public mods in a collection, alphabetically.
func CollectionMakes(ctx context.Context, db *sql.DB, collection string) ([]Make, error) {
	return makes(ctx, db, `gtmods_collection(m.name) = ?`, collection)
}

func makes(ctx context.Context, db *sql.DB, where string, args ...any) ([]Make, error) {
	counts, err := groupCounts(ctx, db, "gtmods_make", where, args...)
	if err != nil {
		return nil, err
	}
	out := []Make{}
	for _, rule := range makeRules {
		if n := counts[rule.Slug]; n > 0 {
			out = append(out, Make{Slug: rule.Slug, Label: rule.Label, ModCount: n})
		}
	}
	return out, nil
}

// Collections returns the collections that have public mods.
func Collections(ctx context.Context, db *sql.DB) ([]Collection, error) {
	counts, err := groupCounts(ctx, db, "gtmods_collection", "1")
	if err != nil {
		return nil, err
	}
	out := []Collection{}
	if n := counts[RebadgedCollection]; n > 0 {
		c := Collection{Slug: RebadgedCollection, Label: "GT4 Rebadged", ModCount: n}
		if c.Makes, err = CollectionMakes(ctx, db, c.Slug); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// MakeLabel returns the display label for a make slug.
func MakeLabel(slug string) string {
	for _, rule := range makeRules {
		if rule.Slug == slug {
			return rule.Label
		}
	}
	return ""
}
