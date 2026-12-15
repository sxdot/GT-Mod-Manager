// gtcarport gt3-to-gt4 <GT3 disc> <GT4 disc> <out folder> <label>... | all: cars of a Gran Turismo 3 disc as a car mod of
// GT4 Revisited (its docs/PLAYING.md "Mod cars", GT3 Revisited's car file format).
//
// Per car: its figures from its rows as sold (chassis, body, engine curve, drivetrain, gearbox, tyre sizes), its showroom
// body (no driver: GT4 Revisited draws the donor's) as a binary glTF whose paint surfaces take the [paints] colour chosen
// (GT3's own colour list), its brake lamps' lenses lit while braking, and dealer pictures drawn from its model with its
// stock rims. The donor (what the file leaves to GT4's data: suspension, brakes, tyre compounds, engine sound,
// the driver) is the same car on the GT4 disc when it has it, else the GT4 car of the same drive closest in power
// and weight.

#include "carport.h"

#include "gt4r/disc/disc.h"
#include "gt4r/formats/db/car_parts.h"
#include "gt4r/formats/db/specdb.h"
#include "gt4r/menu/program_tables.h"

#include "base/config.h"
#include "base/file.h"
#include "disc/disc.h"
#include "formats/model/car_model.h"
#include "formats/model/gltf_export.h"
#include "formats/model/wheel_model.h"
#include "formats/model/wheel_spec.h"
#include "formats/text/charset.h"
#include "game/data/car_database.h"
#include "game/gt_catalog.h"
#include "menu/flow/menu_set.h"
#include "menu/menu_scene.h"
#include "formats/model/gltf.h"
#include "race/paint.h"

#include <algorithm>
#include <cctype>
#include <cmath>
#include <cstdio>
#include <map>
#include <set>
#include <string>
#include <vector>

namespace gt4r::tool {

namespace {

using gt3r::IniDocument;
namespace data = gt3r::data;

// ---- names ----

// The words of a car's name for matching across the games: lower-case letters and digits, a year as its last two digits.
std::set<std::string> words(const std::string& s) {
    std::set<std::string> out;
    std::string w;
    auto flush = [&] {
        if (w.size() == 4 && (w.rfind("19", 0) == 0 || w.rfind("20", 0) == 0) && std::all_of(w.begin(), w.end(), ::isdigit)) w = w.substr(2);
        if (!w.empty()) out.insert(w);
        w.clear();
    };
    for (char c : s) {
        if (std::isalnum(u8(c))) w += char(std::tolower(u8(c)));
        else if (c != '-' && c != '.') flush();
    }
    flush();
    return out;
}
double likeness(const std::set<std::string>& a, const std::set<std::string>& b) {
    size_t both = 0;
    for (const std::string& w : a) both += b.count(w);
    const size_t any = a.size() + b.size() - both;
    return any ? double(both) / double(any) : 0;
}

std::string ini_safe(std::string s) {
    for (char& c : s)
        if (c == '=' || c == ';' || c == '[' || c == ']' || c == '\n' || c == '\r' || c == '#') c = '-';
    while (!s.empty() && (s.back() == ' ' || s.back() == '\0')) s.pop_back();
    return s;
}

// ---- the GT4 disc's cars, the donors ----

struct Gt4Car {
    std::string label, name;
    std::set<std::string> words;
    float ps = 0, kg = 0;
    int drive = -1;
    std::string model;               // its files: car/lod/<model>
    float length = 0, wheelbase = 0; // m
};

std::vector<Gt4Car> gt4_cars(db::SpecDb& sdb) {
    std::vector<Gt4Car> out;
    auto row = [&](const std::string& label, db::PartTable t) -> ByteSpan {
        const std::optional<u32> id = sdb.default_part(label, u32(t));
        const db::Table* table = id ? sdb.table(db::part_table_name(u32(t))) : nullptr;
        return table ? table->row(*id) : ByteSpan();
    };
    for (const db::CarEntry& c : sdb.cars()) {
        const auto ch = db::Chassis::read(row(c.label, db::PartTable::Chassis));
        const auto en = db::Engine::read(row(c.label, db::PartTable::Engine));
        const auto dt = db::Drivetrain::read(row(c.label, db::PartTable::Drivetrain));
        if (!ch || !en || !dt || !ch->weight_kg) continue;
        Gt4Car g{c.label, c.name, words(c.name), en->peak().ps, float(ch->weight_kg), dt->drive, c.model, ch->length_mm * 0.001f,
                 ch->wheelbase_mm * 0.001f};
        if (g.ps > 0) out.push_back(std::move(g));
    }
    return out;
}

// ---- the GT3 disc ----

struct Gt3Disc {
    std::unique_ptr<gt3r::Disc> disc;
    data::CarDatabase db;
    gt3r::text::JisTable jis;
    gt3r::race::CarColors colors;
    std::map<u32, std::string> color_names; // carcolor.db id -> its name

    std::optional<Bytes> read(const std::string& path) const {
        const gt3r::Volume::Entry* e = disc->volume().find(path);
        return e ? std::optional<Bytes>(disc->volume().read(*e)) : std::nullopt;
    }
    std::string text(const std::string& s) const {
        return ini_safe(gt3r::text::game_text_to_utf8(s, jis.empty() ? nullptr : &jis));
    }
};

bool open_gt3(Gt3Disc& d, const std::string& path) {
    d.disc = gt3r::Disc::open(path);
    if (!d.db.load(d.disc->volume())) {
        std::fprintf(stderr, "error: the GT3 disc's car database: %s\n", d.db.player_error().c_str());
        return false;
    }
    if (const auto j = d.read("font/jis2uni.dat"); j && gt3r::text::JisTable::is_utbl(*j)) {
        try {
            d.jis = gt3r::text::JisTable::parse(*j);
        } catch (const std::exception&) {
        }
    }
    if (const auto cc = d.read("database/carcolor.db")) {
        d.colors.parse(*cc);
        // The colours' names (carcolor.sdb), as GT3 Revisited's car export reads them.
        if (const auto sdb = d.read("database/carcolor.sdb")) {
            try {
                const gt3r::db::StringTable st = gt3r::db::StringTable::parse(*sdb);
                const ByteSpan b(*cc);
                const u32 defs = rd32(b, 0x10), n = rd32(b, defs);
                for (u32 i = 0; i < n && defs + 4 + 16 * (i + 1) <= b.size(); ++i) d.color_names[rd32(b, defs + 4 + 16 * size_t(i))] = st.at(rd32(b, defs + 4 + 16 * size_t(i) + 4));
            } catch (const std::exception&) {
            }
        }
    }
    return true;
}

// A disc car a dealer could sell: not the disc's test cars (sample<n>).
bool listed(const data::Car& c) { return c.label.rfind("sample", 0) != 0; }

template <class T> std::optional<T> stock(const data::CarDatabase& db, const data::Car& c, data::TableId t,
                                          std::optional<T> (data::CarDatabase::*get)(u64) const) {
    for (size_t i = 0; i < c.parts.size(); ++i)
        if (data::kCarPartTables[i] == int(t)) return (db.*get)(c.parts[i]);
    return std::nullopt;
}

std::string tire_size(const data::CarDatabase& db, const data::Car& c, data::TableId axle) {
    for (size_t i = 0; i < c.parts.size(); ++i)
        if (data::kCarPartTables[i] == int(axle))
            if (const auto t = db.tire(axle, c.parts[i]))
                if (const ByteSpan* r = db.record(data::TableId::TireSize, t->size); r && r->size() >= 0x0B && (*r)[0x08] && (*r)[0x09] && (*r)[0x0A])
                    return std::to_string((*r)[0x0A] * 5) + "/" + std::to_string((*r)[0x09] * 5) + "R" + std::to_string((*r)[0x08]);
    return {};
}

// The stock front ride height (suspension +0x54, mm), metres; 0 if the car has none.
float stock_ride_height(const data::CarDatabase& db, const data::Car& c) {
    for (size_t i = 0; i < c.parts.size(); ++i)
        if (data::kCarPartTables[i] == int(data::TableId::Suspension))
            if (const ByteSpan* r = db.record(data::TableId::Suspension, c.parts[i]); r && r->size() >= 0x56)
                return float(gt3r::rd16(*r, 0x54)) * 0.001f;
    return 0;
}

// ---- the body ----

// The texels of a texture that differ between two paints of the body: its paint.
std::vector<bool> paint_texels(const gt3r::scene::Texture& a, const gt3r::scene::Texture& b) {
    std::vector<bool> out;
    if (a.width != b.width || a.height != b.height) return out;
    const std::vector<u32> pa(a.rgba.begin(), a.rgba.end()), pb(b.rgba.begin(), b.rgba.end());
    if (pa.size() != pb.size()) return out;
    out.resize(pa.size());
    bool any = false;
    for (size_t i = 0; i < pa.size(); ++i) {
        int d = 0;
        for (int k = 0; k < 3; ++k) d = std::max(d, std::abs(int((pa[i] >> (8 * k)) & 255) - int((pb[i] >> (8 * k)) & 255)));
        out[i] = d > 6;
        any = any || out[i];
    }
    if (!any) out.clear();
    return out;
}

// GT3 draws a car's colour into its body's pictures (one set per paint). `white` is the body with a computed white paint;
// `p0` the same body in its first paint, `others` in each of its other paints. Each triangle on texels that change between
// the first paint and any other is paint (two paints alike in one place, white and silver say, still differ from a third):
// its primitive is split, the paint part marked tintable (the glTF's "paint", which GT4 Revisited colours as [paints] says)
// and drawn white, the rest as it is.
void mark_paint(gt3r::scene::Model& white, const gt3r::scene::Model& p0, const std::vector<gt3r::scene::Model>& others) {
    if (white.textures.size() != p0.textures.size()) return;
    std::map<int, std::vector<bool>> masks;
    for (size_t t = 0; t < p0.textures.size(); ++t) {
        std::vector<bool>& mask = masks[int(t)];
        for (const gt3r::scene::Model& pk : others) {
            if (pk.textures.size() != p0.textures.size()) continue;
            const std::vector<bool> d = paint_texels(p0.textures[t], pk.textures[t]);
            if (d.empty()) continue;
            if (mask.empty()) mask = d;
            else
                for (size_t i = 0; i < mask.size() && i < d.size(); ++i) mask[i] = mask[i] || d[i];
        }
    }
    // The rest of a split primitive keeps the first paint's picture (the computed white also changes texels the two paints
    // share): a copy of it, added once.
    std::map<int, int> first_paint;
    auto plain_picture = [&](int t) {
        auto [it, fresh] = first_paint.try_emplace(t, int(white.textures.size()));
        if (fresh) {
            gt3r::scene::Texture copy = p0.textures[size_t(t)];
            copy.name += "_p0";
            // Its paint texels (where a triangle only partly over the paint samples them: window and trim edges) dark,
            // as the seals there are, whichever colour the car is.
            const std::vector<bool>& mask = masks[t];
            for (size_t i = 0; i < copy.rgba.size() && i < mask.size(); ++i)
                if (mask[i]) copy.rgba[i] = (copy.rgba[i] & 0xFF000000u) | 0x1A1A1Au;
            white.textures.push_back(std::move(copy));
        }
        return it->second;
    };
    for (gt3r::scene::Mesh& mesh : white.meshes) {
        std::vector<u32> indices;
        std::vector<gt3r::scene::Primitive> prims;
        for (const gt3r::scene::Primitive& p : mesh.primitives) {
            const auto m = masks.find(p.texture);
            const bool can = m != masks.end() && !m->second.empty() && !(p.flags & (gt3r::scene::kAlphaBlend | gt3r::scene::kAdditive | gt3r::scene::kEnvironmentMap));
            std::vector<u32> plain, paint;
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count + 0 && i + 2 < mesh.indices.size(); i += 3) {
                bool is_paint = false;
                if (can) {
                    const gt3r::scene::Texture& tx = white.textures[size_t(p.texture)];
                    int hits = 0;
                    float cu = 0, cv = 0;
                    auto at = [&](float u, float v) {
                        u -= std::floor(u), v -= std::floor(v);
                        const u32 x = std::min(tx.width - 1, u32(u * float(tx.width))), y = std::min(tx.height - 1, u32(v * float(tx.height)));
                        return bool(m->second[size_t(y) * tx.width + x]);
                    };
                    for (int k = 0; k < 3; ++k) {
                        const gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i + u32(k)]];
                        hits += at(v.uv[0], v.uv[1]);
                        cu += v.uv[0] / 3, cv += v.uv[1] / 3;
                    }
                    hits += at(cu, cv) ? 2 : 0;
                    is_paint = hits >= 3;
                }
                auto& to = is_paint ? paint : plain;
                to.insert(to.end(), mesh.indices.begin() + i, mesh.indices.begin() + i + 3);
            }
            for (int part = 0; part < 2; ++part) {
                const std::vector<u32>& tris = part ? paint : plain;
                if (tris.empty()) continue;
                gt3r::scene::Primitive q = p;
                q.first_index = u32(indices.size());
                q.index_count = u32(tris.size());
                if (part) q.flags |= gt3r::scene::kTintable;
                else if (can) q.texture = plain_picture(p.texture);
                indices.insert(indices.end(), tris.begin(), tris.end());
                prims.push_back(q);
            }
        }
        mesh.indices = std::move(indices);
        mesh.primitives = std::move(prims);
    }
}

// A maker's name as GT4 Revisited compares them: lower case, without spaces, dashes, dots, underscores or apostrophes
// ("Mine's" is GT4's "mines", "Citroën" its "citroen").
std::string maker_key(const std::string& name) {
    std::string k;
    for (size_t i = 0; i < name.size(); ++i) {
        const unsigned char ch = static_cast<unsigned char>(name[i]);
        if (ch == 0xC3 && i + 1 < name.size()) { // (the accented Latin letters GT3's makers have: è é ê ë)
            const unsigned char nx = static_cast<unsigned char>(name[++i]);
            if (nx >= 0xA8 && nx <= 0xAB) k += 'e';
            continue;
        }
        if (std::isalnum(ch)) k += char(std::tolower(ch));
    }
    return k;
}

// The country (the GT4 program's codes) of a GT3 maker GT4 lacks.
std::string maker_country(const std::string& key) {
    static const std::map<std::string, std::string> k = {
        {"gillet", "BE"}, {"lister", "GB"}, {"tickford", "AU"}, {"mclaren", "GB"}, {"williams", "GB"}, {"porsche", "DE"},
        {"lamborghini", "IT"}, {"ferrari", "IT"}, {"pagani", "IT"}, {"panoz", "US"}, {"shelby", "US"}, {"acura", "US"},
        {"vauxhall", "GB"}, {"opel", "DE"}, {"tvr", "GB"}, {"jaguar", "GB"}, {"lotus", "GB"}, {"mini", "GB"}, {"ruf", "DE"}};
    const auto it = k.find(key);
    return it == k.end() ? "JP" : it->second;
}

struct Port {
    Gt3Disc* gt3 = nullptr;
    const std::vector<Gt4Car>* gt4 = nullptr;
    std::string out;
    int ported = 0, failed = 0;
    std::map<std::string, std::string> gt4_makers; // maker_key -> the GT4 program's key
    std::set<std::string> gt4_tuners;              // maker_key of the program's tuners (Nismo, Mugen, Spoon ...)
    std::map<std::string, std::string> new_makers; // maker_key -> the name of a maker GT4 lacks (makers/<key>.ini)
};

// The car's [car] maker for GT4 Revisited: GT4's own maker where it has it, else a maker of the mod's own (its file is
// written once all cars are). A tuner of GT4's (Nismo, Mugen) is no maker there: the donor's maker stays (empty). GT3's
// cars that it files under no maker ("-": cars of the disc it never sells) are named by their labels.
// A GT3 car's maker by name: its own, or for a car GT3 files under "-", the one its label names (empty when none does).
std::string maker_name(const std::string& gt3_maker, const std::string& label) {
    if (!maker_key(gt3_maker).empty()) return gt3_maker;
    static const std::pair<const char*, const char*> by_label[] = {
        {"mclaren", "McLaren"}, {"williams", "Williams"}, {"lotus", "Lotus"}, {"_996", "Porsche"}, {"996", "Porsche"},
        {"diablo", "Lamborghini"}, {"ferrari", "Ferrari"}};
    for (const auto& [prefix, maker] : by_label)
        if (label.rfind(prefix, 0) == 0) return maker;
    return {};
}

std::string gt4_maker(Port& p, const std::string& gt3_maker, const std::string& label) {
    const std::string name = maker_name(gt3_maker, label);
    if (name.empty()) return {};
    std::string key = maker_key(name);
    if (key == "mercedesbenz") key = "mercedes"; // (GT4's name for it)
    if (const auto it = p.gt4_makers.find(key); it != p.gt4_makers.end()) return it->second;
    if (p.gt4_tuners.count(key)) return {};
    p.new_makers.try_emplace(key, name);
    return name;
}

// A price for a car GT3 sells for none (prizes, hidden cars): the price of the car of the same maker nearest its year that
// has one, else 100 Cr. Every car the player brings across is on sale.
u32 price_for(const data::CarDatabase& db, const data::Car& c) {
    if (c.price) return c.price;
    u32 best = 0;
    int nearest = 1 << 30;
    for (const data::Car& o : db.cars())
        if (o.price && o.maker == c.maker && std::abs(int(o.year) - int(c.year)) < nearest) nearest = std::abs(int(o.year) - int(c.year)), best = o.price;
    return best ? best : 100;
}

// The GT3 car's own rim as a mod wheel of GT4 Revisited's (wheels/<label>.ini in the engine's format; GT4 Revisited's
// WHEEL_PACKS.md): the disc's rims for the car, races' wheel/<model> and the menus' menu/wheel/<model>, as
// `gt3tool model <iso> wheel/<model> <dir> --gltf` exports a rim. Current GT4 Revisited fits it automatically
// through the car's [model] wheel, in menus and races. Empty when the disc has none.
std::string port_rim(const Port& p, const std::string& model, const std::string& label, const std::string& brand) {
    const std::string wl = rim_label("g3_", label);
    std::string files[2];
    const char* dirs[2] = {"menu/wheel/", "wheel/"};
    for (int k = 0; k < 2; ++k)
        try {
            std::optional<Bytes> data = p.gt3->read(dirs[k] + model);
            // Some discs/modded games only embed stock rims in the complete car file.
            if (!data || !gt3r::WheelFile::is_wheel(*data)) {
                const auto car = p.gt3->read(std::string(k == 0 ? "menu/cars/" : "cars/day/") + model);
                if (car && gt3r::CarFile::is_car(*car)) {
                    const auto wheel = gt3r::CarFile::parse(*car).wheel;
                    data = Bytes(wheel.begin(), wheel.end());
                }
            }
            if (!data || !gt3r::WheelFile::is_wheel(*data)) continue;
            gt3r::gtm1::Options o;
            o.run.lod = 0;
            o.reflection = true;
            const gt3r::scene::Model rim = gt3r::load_wheel_model(*data, o, model);
            bool any = false;
            for (const gt3r::scene::Mesh& mesh : rim.meshes)
                for (const gt3r::scene::Primitive& q : mesh.primitives)
                    if (mesh.lod == 0) any |= q.index_count >= 3;
            if (!any) continue;
            const std::string f = "models/" + wl + (k == 0 ? "_menu" : "_race") + ".glb";
            if (gt3r::write_host_file(p.out + "/" + f, rim_glb(rim))) files[k] = f;
        } catch (const std::exception& e) {
            std::printf("  %s: %s%s not converted (%s)\n", label.c_str(), dirs[k], model.c_str(), e.what());
        }
    if (files[0].empty() && files[1].empty()) return {};
    gt3r::host_make_dir(p.out + "/wheels");
    IniDocument w;
    w.set("wheel", "label", wl);
    if (!files[0].empty()) w.set("wheel", "menu", files[0]);
    if (!files[1].empty()) w.set("wheel", "race", files[1]);
    if (!brand.empty()) w.set("wheel", "brand", brand);
    w.set("wheel", "for_sale", brand.empty() ? "no" : "yes");
    return w.save(p.out + "/wheels/" + wl + ".ini") ? wl : std::string();
}

bool port_car(Port& p, const data::Car& c) {
    const data::CarDatabase& db = p.gt3->db;
    auto fail = [&](const std::string& m) {
        std::printf("  %s: %s\n", c.label.c_str(), m.c_str());
        ++p.failed;
        return false;
    };
    const auto ch = stock(db, c, data::TableId::Chassis, &data::CarDatabase::chassis);
    const auto en = stock(db, c, data::TableId::Engine, &data::CarDatabase::engine);
    const auto dt = stock(db, c, data::TableId::Drivetrain, &data::CarDatabase::drivetrain);
    const auto bo = stock(db, c, data::TableId::RacingModify, &data::CarDatabase::body);
    const auto ge = stock(db, c, data::TableId::Gear, &data::CarDatabase::gearbox);
    if (!ch || !en || !dt || !ch->weight_kg) return fail("no chassis, engine or drivetrain on the disc");
    const std::string model = db.model_of(c);
    const std::string label = c.label + "_gt3";
    if (label.size() > 40) return fail("its label is too long for GT4 Revisited");
    const std::string name = p.gt3->text(c.latin_name.empty() ? c.name : c.latin_name);
    const std::string maker = p.gt3->text(c.maker);

    // The engine: the torque curve (kgf m) as N m, made as strong as the catalogue says.
    float peak = 0;
    for (size_t i = 0; i < en->rpm.size() && i < en->torque.size(); ++i) peak = std::max(peak, en->torque[i] * float(en->rpm[i]) / 716.2f);
    const float scale = peak > 0 && en->power_ps ? float(en->power_ps) / peak : 1.0f;
    const int drive = dt->drive_type <= 4 ? dt->drive_type : 0;

    // The donor: the same car on the GT4 disc, else the nearest in power and weight with the same drive.
    std::set<std::string> mine = words(maker + " " + name);
    if (c.year) mine.insert(fmt(c.year % 100, 0).size() == 1 ? "0" + fmt(c.year % 100) : fmt(c.year % 100));
    // The same car: the same label (most of GT3's cars have GT4's), else the GT4 name holding most of the GT3 name's words
    // and its year (GT4's names say more: "Sedan", "Version", the chassis code), the same drive.
    const Gt4Car* donor = nullptr;
    for (const Gt4Car& g : *p.gt4)
        if (g.label == c.label && g.drive == drive) donor = &g;
    if (!donor) {
        const std::string year = c.year ? (c.year % 100 < 10 ? "0" : "") + std::to_string(c.year % 100) : std::string();
        double best_cover = 0.8, best_like = 0;
        for (const Gt4Car& g : *p.gt4) {
            if (g.drive != drive || (!year.empty() && !g.words.count(year))) continue;
            size_t found = 0, counted = 0;
            for (const std::string& w : mine)
                if (w.size() > 1 || std::isdigit(u8(w[0]))) ++counted, found += g.words.count(w);
            const double cover = counted ? double(found) / double(counted) : 0, l = likeness(mine, g.words);
            if (cover > best_cover || (cover == best_cover && donor && l > best_like)) best_cover = cover, best_like = l, donor = &g;
        }
    }
    const bool same = donor != nullptr;
    if (!donor) {
        float best = 1e9f;
        const float ps = en->power_ps ? float(en->power_ps) : peak;
        for (const Gt4Car& g : *p.gt4) {
            const float score = std::fabs(std::log(g.ps / std::max(1.0f, ps))) + std::fabs(std::log(g.kg / float(ch->weight_kg))) + (g.drive == drive ? 0 : 10);
            if (score < best) best = score, donor = &g;
        }
    }
    if (!donor) return fail("no GT4 car to borrow from");

    // ---- the body ----
    IniDocument out;
    std::string model_file, rim, picture, thumb;
    std::array<std::string, 3> time_files;
    gt3r::race::LampDefs lamps;
    bool own_lamps = false;
    const std::optional<Bytes> file = p.gt3->read("menu/cars/" + model);
    const std::vector<u32>* paint_ids = p.gt3->colors.ids(model);
    std::vector<std::pair<std::string, u32>> paints;
    if (paint_ids)
        for (size_t i = 0; i < paint_ids->size(); ++i) {
            std::string nm = p.gt3->text(p.gt3->color_names[(*paint_ids)[i]]);
            paints.push_back({nm.empty() ? "Color " + std::to_string(i + 1) : nm, p.gt3->colors.rgb((*paint_ids)[i])});
        }
    if (file) {
        try {
            auto body_from = [&](ByteSpan source) {
                gt3r::CarModelOptions o;
                o.lod = 0;
                o.wheels = false;
                o.reflection = false;
                o.resolve_paint = false;
                o.paint = 0;
                gt3r::scene::Model lit;
                o.brake_body = &lit;
                gt3r::scene::Model body = gt3r::load_car_model(source, o, model);
                o.brake_body = nullptr;
                if (paints.size() >= 2) {
                    gt3r::scene::Model p0 = body;
                    std::vector<gt3r::scene::Model> others;
                    for (u32 k = 1; k < paints.size() && k < 32; ++k) {
                        o.paint = k;
                        others.push_back(gt3r::load_car_model(source, o, model));
                    }
                    gt3r::gtm1::ComputedPaint white;
                    white.rgb = 0xFFFFFF, white.finish = 0;
                    for (const auto& [n, rgb] : paints) white.paint_rgb.push_back(rgb), (void)n;
                    o.paint = 0;
                    o.computed_paint = white;
                    body = gt3r::load_car_model(source, o, model);
                    o.computed_paint.reset();
                    mark_paint(body, p0, others);
                }
                tag_lamps(body, lit, true);
                const float ride = stock_ride_height(db, c);
                for (auto& mesh : body.meshes)
                    for (auto& v : mesh.vertices) v.pos[1] += ride;
                return body;
            };
            gt3r::scene::Model body = body_from(*file);

            // The car on its stock rims (the dealer pictures, and where its wheels are).
            gt3r::CarModelOptions w;
            w.lod = 0;
            w.reflection = false;
            w.resolve_paint = false;
            w.menu_tyres = true;
            w.wheel_spec = gt3r::wheel_spec_from_database(db, model);
            const gt3r::scene::Model shown = gt3r::load_car_model(*file, w, model);

            model_file = "models/" + label + ".glb";
            // Use the source game's real race variants, not the showroom body with fake red tails.
            // They carry the night lenses, headlamp geometry and each time of day's textures.
            const auto lamp_file = p.gt3->read("cars/night/" + model).value_or(*file);
            lamps = gt3r::race::lamp_defs(gt3r::race::CarLampSet::parse(gt3r::CarFile::parse(lamp_file).info));
            // format_lamps adds the same stock ride height as body_from.
            own_lamps = true;
            for (size_t t = 0; t < 3; ++t) {
                const char* times[] = {"day", "eve", "night"};
                auto source = p.gt3->read(std::string("cars/") + times[t] + "/" + model);
                if (!source && t != 0) source = p.gt3->read("cars/day/" + model);
                gt3r::scene::Model race_body = source ? body_from(*source) : body;
                if (t != 0) light_tails(race_body, lamps, stock_ride_height(db, c));
                const std::string path = "models/" + label + "_" + times[t] + ".glb";
                if (!gt3r::write_host_file(p.out + "/" + path, compact_glb(race_body)))
                    return fail("could not write " + path);
                time_files[t] = path;
            }
            if (!gt3r::write_host_file(p.out + "/" + model_file, compact_glb(body)))
                return fail("could not write " + model_file);
            rim = port_rim(p, model, label, maker_name(maker, c.label));

            // The dealer pictures: the car in its first colour on its stock rims.
            if (write_png(p.out + "/images/" + label + ".png", render_car(shown, 320, 200))) picture = "images/" + label + ".png";
            if (write_png(p.out + "/images/" + label + "_thumb.png", render_car(shown, 100, 60))) thumb = "images/" + label + "_thumb.png";
        } catch (const std::exception& e) {
            std::printf("  %s: body not converted (%s); the donor's body is used\n", c.label.c_str(), e.what());
            model_file.clear();
        }
    }

    // ---- the car file ----
    out.set("car", "label", label);
    out.set("car", "name", name.empty() ? c.label : name);
    if (const std::string m = gt4_maker(p, maker, c.label); !m.empty()) out.set("car", "maker", m);
    if (c.year) out.set("car", "year", std::to_string(c.year));
    out.set("car", "price", std::to_string(price_for(db, c)));
    const u8 category = c.bytes.size() > 0xF1 ? c.bytes[0xF1] : 0; // 0 production, 1 race, 2 rally
    out.set("car", "category", category ? "racing" : "normal");
    out.set("car", "donor", donor->label);
    // Lights and rims come from the source car, independently of its physics donor.
    if (own_lamps) write_lamps(out, lamps, stock_ride_height(db, c));
    if (!model_file.empty()) out.set("car", "fit_body", "no");

    out.set("body", "weight_kg", std::to_string(ch->weight_kg));
    if (ch->front_weight_pct) out.set("body", "front_weight_pct", std::to_string(ch->front_weight_pct));
    if (ch->length_mm) out.set("body", "length_mm", std::to_string(ch->length_mm));
    if (bo && bo->width_mm) out.set("body", "width_mm", std::to_string(bo->width_mm));
    if (ch->height_mm) out.set("body", "height_mm", std::to_string(ch->height_mm));
    if (ch->wheelbase_mm) out.set("body", "wheelbase_mm", std::to_string(ch->wheelbase_mm));
    if (bo && bo->front_tread_mm) out.set("body", "front_track_mm", std::to_string(bo->front_tread_mm));
    if (bo && bo->rear_tread_mm) out.set("body", "rear_track_mm", std::to_string(bo->rear_tread_mm));

    if (en->rpm.size() > 1 && en->rpm.size() == en->torque.size()) {
        const size_t n = en->rpm.size();
        std::string curve;
        for (size_t k = 0; k < std::min<size_t>(n, 24); ++k) {
            const size_t i = n <= 24 ? k : size_t(std::lround(double(k) * double(n - 1) / 23.0));
            if (!curve.empty()) curve += ' ';
            curve += std::to_string(en->rpm[i]) + ":" + fmt(en->torque[i] * scale * 9.80665);
        }
        out.set("powertrain", "curve", curve);
    }
    if (en->rpm_limit_x100) out.set("powertrain", "max_rpm", std::to_string(en->rpm_limit_x100 * 100));
    if (!en->layout.empty()) out.set("powertrain", "layout", ini_safe(en->layout));
    if (!en->aspiration.empty()) out.set("powertrain", "aspiration", ini_safe(en->aspiration));
    if (!en->displacement.empty()) out.set("powertrain", "displacement", ini_safe(en->displacement));

    static const char* kDrive[] = {"FR", "FF", "AWD", "MR", "RR"};
    out.set("drivetrain", "drive", kDrive[drive]);
    if (ge && ge->gears > 0 && ge->gears <= 11 && ge->ratios.size() >= ge->gears &&
        std::all_of(ge->ratios.begin(), ge->ratios.begin() + ge->gears, [](float r) { return r > 0.1f; })) {
        std::string g;
        for (int i = 0; i < ge->gears; ++i) g += (i ? " " : "") + fmt(ge->ratios[size_t(i)], 3);
        out.set("drivetrain", "gears", g);
        if (ge->final_drive > 0.1f) out.set("drivetrain", "final_drive", fmt(ge->final_drive, 3));
        if (ge->reverse > 0.1f) out.set("drivetrain", "reverse", fmt(ge->reverse, 3));
    }
    const std::string front = tire_size(db, c, data::TableId::FrontTire), rear = tire_size(db, c, data::TableId::RearTire);
    if (!front.empty()) out.set("tires", "front", front);
    if (!rear.empty()) out.set("tires", "rear", rear);

    // On sale at its maker's dealer: the player chose it (GT3 sells some cars only as prizes, and never its hidden ones).
    out.set("dealer", "for_sale", "yes");
    if (!picture.empty()) out.set("dealer", "picture", picture);
    if (!thumb.empty()) out.set("dealer", "thumb", thumb);
    if (!model_file.empty()) {
        out.set("model", "file", model_file);
        out.set("model", "menu", model_file);
        const char* times[] = {"day", "eve", "night"};
        for (size_t t = 0; t < time_files.size(); ++t)
            if (!time_files[t].empty()) out.set("model", times[t], time_files[t]);
        if (!rim.empty()) out.set("model", "wheel", rim); // its own rim (wheels/<rim>.ini)
        // The paint surfaces are white: GT3's colours, in its order (without them the car keeps its first colour).
        bool tinted = paints.size() >= 2;
        for (const auto& [n, rgb] : paints) {
            if (!tinted) break;
            char hex[8];
            std::snprintf(hex, sizeof hex, "#%02X%02X%02X", rgb & 0xFF, rgb >> 8 & 0xFF, rgb >> 16 & 0xFF);
            std::string key = n;
            for (int k = 2; out.get("paints", key); ++k) key = n + " " + std::to_string(k);
            out.set("paints", key, hex);
        }
    }

    const std::string header = "; " + out.get("car", "name").value_or(c.label) + ", converted from Gran Turismo 3 by GT Mod Manager (gtcarport).\n"
                               "; GT4's " + donor->label + " lends what the file leaves out (suspension, brakes, compounds, engine sound).\n";
    const std::string text = header + out.serialize();
    if (!gt3r::write_host_file(p.out + "/cars/" + label + ".ini", ByteSpan(reinterpret_cast<const u8*>(text.data()), text.size())))
        return fail("could not write the car file");
    std::printf("  %-34s donor %-30s%s %4d PS %5d kg %s%s%s\n", label.c_str(), donor->label.c_str(), same ? " (same car)" : "", int(en->power_ps),
                int(ch->weight_kg), kDrive[drive], model_file.empty() ? "  (donor's body)" : "",
                rim.empty() ? "  (source wheels unavailable)" : "  original wheels");
    ++p.ported;
    return true;
}

} // namespace

int list_gt3_cars(const std::string& gt3_disc) {
    Gt3Disc d;
    if (!open_gt3(d, gt3_disc)) return 1;
    // First the disc itself (its serial, so its cars install as a set of their own, and its name).
    std::printf("#disc\t%s\t%s\n", d.disc->info().serial.c_str(), d.disc->info().description.c_str());
    for (const data::Car& c : d.db.cars()) {
        if (!listed(c)) continue;
        const std::string name = d.text(c.latin_name.empty() ? c.name : c.latin_name);
        std::printf("%s\t%s\t%s\t%d\n", c.label.c_str(), name.c_str(), d.text(c.maker).c_str(), int(c.year));
    }
    return 0;
}

namespace {

// The part of a menu picture an element shows.
std::optional<Picture> shown_picture(const gt3r::menu::MenuScene& scene, const gt3r::menu::Element& e) {
    if (!e.image || e.image->image >= scene.images().size()) return std::nullopt;
    const gt3r::menu::MenuImage& img = scene.images()[e.image->image];
    if (!img.width || !img.height || img.rgba.size() < size_t(img.width) * img.height) return std::nullopt;
    float u0 = 1, u1 = 0, v0 = 1, v1 = 0;
    for (int i = 0; i < 4; ++i) {
        u0 = std::min(u0, e.image->uv[size_t(2 * i)]), u1 = std::max(u1, e.image->uv[size_t(2 * i)]);
        v0 = std::min(v0, e.image->uv[size_t(2 * i + 1)]), v1 = std::max(v1, e.image->uv[size_t(2 * i + 1)]);
    }
    const auto at = [](float f, u32 size) { return u32(std::clamp(std::lround(f * float(size)), 0L, long(size))); };
    const u32 x0 = at(u0, img.width), x1 = at(u1, img.width), y0 = at(v0, img.height), y1 = at(v1, img.height);
    if (x1 <= x0 || y1 <= y0) return std::nullopt;
    Picture p{x1 - x0, y1 - y0, {}};
    for (u32 y = y0; y < y1; ++y) p.rgba.insert(p.rgba.end(), img.rgba.begin() + size_t(y) * img.width + x0, img.rgba.begin() + size_t(y) * img.width + x1);
    return p;
}

// A drawn car in place of the pictures missing: the dealer's 640 x 448 and the strip's 51 x 27, on a dark backdrop.
int write_pictures(std::optional<Picture> picture, std::optional<Picture> thumb, const std::function<gt3r::scene::Model()>& model,
                   const std::string& out, const std::string& name) {
    constexpr u32 kBackdrop = 0xFF1C1816; // (R in the low byte)
    const char *from = "the disc's", *thumb_from = from;
    if (!picture || !thumb) {
        const gt3r::scene::Model m = model();
        if (!picture) picture = fit(render_car(m, 576, 360), 640, 448, kBackdrop), from = "drawn";
        if (!thumb) thumb = fit(render_car(m, 204, 108), 51 * 2, 27 * 2, kBackdrop), thumb_from = "drawn";
    }
    if (!write_png(out + "/" + name + ".png", *picture) || !write_png(out + "/" + name + "_thumb.png", *thumb)) {
        std::fprintf(stderr, "error: could not write the pictures to %s\n", out.c_str());
        return 1;
    }
    std::printf("picture\t%s\nthumb\t%s\n", from, thumb_from);
    return 0;
}

} // namespace

int car_pictures(const std::string& glb, const std::string& out, const std::string& name) {
    const std::optional<Bytes> b = gt3r::read_host_file(glb);
    if (!b) {
        std::fprintf(stderr, "error: %s not read\n", glb.c_str());
        return 1;
    }
    return write_pictures(std::nullopt, std::nullopt, [&] { return gt3r::load_glb(*b, {}, "body"); }, out, name);
}

int gt3_pictures(const std::string& gt3_disc, const std::string& label, const std::string& out, const std::string& name) {
    Gt3Disc d;
    if (!open_gt3(d, gt3_disc)) return 1;
    const data::Car* car = d.db.car(label);
    if (!car) {
        std::fprintf(stderr, "error: the disc has no car %s\n", label.c_str());
        return 1;
    }
    using gt3r::menu::MblFile;
    using gt3r::menu::MenuScene;
    using gt3r::menu::flow::MenuSet;
    // The car itself, then the disc's other entries of the same car: the same body, or the label without a variant's ending.
    const std::string body = d.db.model_of(*car);
    std::vector<std::string> same{label};
    for (const data::Car& c : d.db.cars())
        if (c.label != label && !body.empty() && d.db.model_of(c) == body) same.push_back(c.label);
    for (const char* ending : {"_ext", "_org", "_opt"})
        if (const std::string e = ending; label.size() > e.size() && label.compare(label.size() - e.size(), e.size(), e) == 0 &&
                                          d.db.car(label.substr(0, label.size() - e.size())))
            same.push_back(label.substr(0, label.size() - e.size()));
    auto flow_of = [&](const char* set) -> std::optional<MblFile> {
        const std::optional<Bytes> b = d.read(std::string("menu/") + set + ".mbl");
        if (!b) return std::nullopt;
        try {
            return MblFile::parse(*b);
        } catch (const std::exception&) {
            return std::nullopt;
        }
    };
    // A page's layout, in the first language the disc has it in.
    auto scene_of = [&](const MblFile& flow, const char* set, const std::string& page) -> std::optional<MenuScene> {
        for (const char* const* lang = gt3r::menu::kMenuLanguages; *lang; ++lang)
            if (const auto b = d.read(MenuSet::pmb_path(*lang, set, MenuSet::page_pmb(flow, page)))) {
                try {
                    if (MenuScene s = MenuScene::load(*b); s.file().find_page(page) >= 0) return s;
                } catch (const std::exception&) {
                }
            }
        return std::nullopt;
    };
    std::optional<Picture> picture, thumb;
    // The dealer's: the strip button is the thumbnail, the item's first layer the full picture.
    if (const std::optional<MblFile> flow = flow_of("gt_mode")) {
        const gt3r::game::Catalog catalog = gt3r::game::Catalog::from_mbl(*flow, &d.db);
        for (const std::string& l : same) {
            const gt3r::game::DealerCar* sold = catalog.dealer_car(l);
            if (!sold) continue;
            const std::optional<MenuScene> scene = scene_of(*flow, "gt_mode", sold->dealer);
            if (!scene) continue;
            const gt3r::menu::Page& page = scene->file().pages[size_t(scene->file().find_page(sold->dealer))];
            for (const gt3r::menu::Element& e : page.items)
                if (!thumb && e.name == sold->item) thumb = shown_picture(*scene, e);
            for (const gt3r::menu::MblItem& it : flow->pages[size_t(flow->find_page(sold->dealer))].items)
                for (const gt3r::menu::Layer& layer : page.layers)
                    if (it.name == sold->item && layer.name == it.str40)
                        for (const gt3r::menu::Element& e : layer.elements)
                            if (!picture) picture = shown_picture(*scene, e);
            if (picture && thumb) break;
        }
    }
    // Arcade's car list has nearly every car's thumbnail ("<label>_mini").
    if (!thumb)
        if (const std::optional<MblFile> flow = flow_of("arcade"))
            if (const std::optional<MenuScene> scene = scene_of(*flow, "arcade", "ar/select_car")) {
                const gt3r::menu::Page& page = scene->file().pages[size_t(scene->file().find_page("ar/select_car"))];
                for (const std::string& l : same)
                    for (const gt3r::menu::Layer& layer : page.layers)
                        for (const gt3r::menu::Element& e : layer.elements)
                            if (!thumb && e.name == l + "_mini") thumb = shown_picture(*scene, e);
            }
    return write_pictures(std::move(picture), std::move(thumb), [&] {
        const std::optional<Bytes> file = d.read("menu/cars/" + body);
        if (!file) throw std::runtime_error("the disc has no showroom model of " + label);
        gt3r::CarModelOptions w;
        w.lod = 0;
        w.reflection = false;
        w.resolve_paint = false;
        w.menu_tyres = true;
        w.wheel_spec = gt3r::wheel_spec_from_database(d.db, body);
        return gt3r::load_car_model(*file, w, body);
    }, out, name);
}

int gt3_specs(const std::string& gt3_disc) {
    Gt3Disc d;
    if (!open_gt3(d, gt3_disc)) return 1;
    const data::CarDatabase& db = d.db;
    // The makers with a dealer in GT Mode: the menus list no other maker's cars.
    std::map<u16, std::string> dealers;
    if (const auto flow = d.read("menu/gt_mode.mbl")) {
        try {
            dealers = gt3r::game::maker_countries(gt3r::game::Catalog::from_mbl(gt3r::menu::MblFile::parse(*flow), &db), db);
        } catch (const std::exception&) {
        }
    }
    std::printf("#disc\t%s\t%s\n", d.disc->info().serial.c_str(), d.disc->info().description.c_str());
    for (const data::Car& c : db.cars()) {
        if (!listed(c)) continue;
        const auto ch = stock(db, c, data::TableId::Chassis, &data::CarDatabase::chassis);
        const auto en = stock(db, c, data::TableId::Engine, &data::CarDatabase::engine);
        const auto dt = stock(db, c, data::TableId::Drivetrain, &data::CarDatabase::drivetrain);
        const auto bo = stock(db, c, data::TableId::RacingModify, &data::CarDatabase::body);
        const auto ge = stock(db, c, data::TableId::Gear, &data::CarDatabase::gearbox);
        if (!ch || !en || !dt) continue;
        std::string line = c.label + "\t" + d.text(c.latin_name.empty() ? c.name : c.latin_name) + "\t" + d.text(c.maker) + "\t" + std::to_string(int(c.year));
        auto put = [&](const char* key, const std::string& v) {
            if (!v.empty()) line += "\t" + std::string(key) + "=" + v;
        };
        auto num = [&](const char* key, double v, int decimals = 0) {
            if (v > 0) put(key, fmt(v, decimals));
        };
        const u8 category = c.bytes.size() > 0xF1 ? c.bytes[0xF1] : 0;
        put("car.category", category == 1 ? "race" : category == 2 ? "rally" : "production");
        num("car.price", price_for(db, c));
        if (const auto country = dealers.find(c.maker_id); country != dealers.end()) put("car.dealer", country->second);
        num("body.weight_kg", ch->weight_kg);
        num("body.front_weight_pct", ch->front_weight_pct);
        num("body.length_mm", ch->length_mm);
        num("body.height_mm", ch->height_mm);
        num("body.wheelbase_mm", ch->wheelbase_mm);
        if (bo) {
            num("body.width_mm", bo->width_mm);
            num("body.front_track_mm", bo->front_tread_mm);
            num("body.rear_track_mm", bo->rear_tread_mm);
        }
        num("body.ride_height_mm", stock_ride_height(db, c) * 1000.0);
        // The curve as the car file loader stores it: 0.01 kgf m steps of 0.098 N m, the output factor beside it.
        std::string curve;
        for (size_t i = 0; i < en->rpm.size() && i < en->torque.size() && i < 16; ++i)
            curve += (i ? " " : "") + std::to_string(en->rpm[i]) + ":" + fmt(en->torque[i] * 9.8, 1);
        put("powertrain.type", "engine");
        put("powertrain.curve", curve);
        num("powertrain.rated_kw", en->power_ps / 1.35962, 2);
        num("powertrain.torque_nm", en->torque_kgfm * 9.80665, 1);
        num("powertrain.max_rpm", en->rpm_limit_x100 * 100);
        num("powertrain.idle_rpm", en->unknown_44 * 10);
        num("powertrain.output_pct", en->torque_scale_pct);
        put("powertrain.layout", ini_safe(d.text(en->layout)));
        put("powertrain.aspiration", ini_safe(d.text(en->aspiration)));
        put("powertrain.displacement", ini_safe(d.text(en->displacement)));
        num("powertrain.sound_id", en->sound_id);
        static const char* kDrive[] = {"FR", "FF", "AWD", "MR", "RR"};
        if (dt->drive_type <= 4) put("drivetrain.drive", kDrive[dt->drive_type]);
        if (dt->drive_type == 2) num("drivetrain.front_torque_pct", dt->front_torque[2]);
        if (ge && ge->gears > 0 && ge->gears <= 7 && ge->ratios.size() >= ge->gears &&
            std::all_of(ge->ratios.begin(), ge->ratios.begin() + ge->gears, [](float r) { return r > 0.1f; })) {
            std::string g;
            for (int i = 0; i < ge->gears; ++i) g += (i ? " " : "") + fmt(ge->ratios[size_t(i)], 3);
            put("drivetrain.gears", g);
            num("drivetrain.final_drive", ge->final_drive, 3);
            num("drivetrain.reverse", std::abs(ge->reverse), 3);
        }
        put("tires.front", tire_size(db, c, data::TableId::FrontTire));
        put("tires.rear", tire_size(db, c, data::TableId::RearTire));
        std::printf("%s\n", line.c_str());
    }
    return 0;
}

int gt3_to_gt4(const std::string& gt3_disc, const std::string& gt4_disc, const std::string& out, const std::vector<std::string>& labels) {
    Gt3Disc d;
    if (!open_gt3(d, gt3_disc)) return 1;
    const std::unique_ptr<gt4r::Disc> disc4 = gt4r::Disc::open(gt4_disc);
    gt3r::Volume* vol = &disc4->volume();
    db::SpecDb sdb(
        [vol](const std::string& path) -> std::optional<Bytes> {
            const gt3r::Volume::Entry* e = vol->find(path);
            return e ? std::optional<Bytes>(vol->read(*e)) : std::nullopt;
        },
        [vol](const std::string& dir) { return vol->list_dir(dir); }, "american");
    const std::vector<Gt4Car> gt4 = gt4_cars(sdb);
    if (gt4.empty()) {
        std::fprintf(stderr, "error: the GT4 disc lists no cars\n");
        return 1;
    }
    for (const char* sub : {"", "/cars", "/models", "/images"}) gt3r::host_make_dir(out + sub);
    IniDocument m;
    m.set("mod", "name", "Gran Turismo 3 cars");
    m.set("mod", "version", "1");
    m.set("mod", "author", "converted by GT Mod Manager");
    m.set("mod", "description", "Cars of your Gran Turismo 3 disc (" + d.disc->info().serial + "), converted by GT Mod Manager. They hold that disc's data: for your own use.");
    m.save(out + "/mod.ini");

    Port p{&d, &gt4, out};
    // The GT4 program's makers and tuners by name: a car names GT4's maker where it has one.
    try {
        if (const std::shared_ptr<const gt3r::CoreImage> image = disc4->program_image()) {
            const menu::ProgramTables names = menu::ProgramTables::find(image->program, image->load_address);
            for (const auto& [n, key] : names.makers) p.gt4_makers.try_emplace(maker_key(key), key);
            for (const auto& [n, key] : names.tuners)
                if (!p.gt4_makers.count(maker_key(key))) p.gt4_tuners.insert(maker_key(key));
        }
    } catch (const std::exception&) {
    }
    const bool all = labels.size() == 1 && labels[0] == "all";
    std::set<std::string> want(labels.begin(), labels.end());
    std::printf("Gran Turismo 3 cars for GT4 Revisited: %zu GT4 donors\n", gt4.size());
    for (const data::Car& c : d.db.cars())
        if (listed(c) && (all || want.erase(c.label))) port_car(p, c);
    for (const std::string& l : want)
        if (!all) std::printf("  %s: not a car of this disc\n", l.c_str()), ++p.failed;
    // The makers GT4 lacks, each a maker file on its country's page (GT4 Revisited's docs/PLAYING.md "Mod cars").
    if (!p.new_makers.empty()) gt3r::host_make_dir(out + "/makers");
    for (const auto& [key, name] : p.new_makers) {
        IniDocument mk;
        mk.set("maker", "name", name);
        mk.set("maker", "country", maker_country(key));
        mk.save(out + "/makers/" + key + ".ini");
        std::printf("  maker %s: a dealer of its own (%s)\n", name.c_str(), maker_country(key).c_str());
    }
    std::printf("%d cars converted, %d not\n", p.ported, p.failed);
    return p.failed && !p.ported ? 1 : 0;
}

} // namespace gt4r::tool
