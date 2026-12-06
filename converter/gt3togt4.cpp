// gtcarport gt3-to-gt4 <GT3 disc> <GT4 disc> <out folder> <label>... | all: cars of a Gran Turismo 3 disc as a car mod of
// GT4 Revisited (its docs/PLAYING.md "Mod cars", GT3 Revisited's car file format).
//
// Per car: its figures from its rows as sold (chassis, body, engine curve, drivetrain, gearbox, tyre sizes), its showroom
// body (no driver: GT4 Revisited draws the donor's) as a binary glTF whose paint surfaces take the [paints] colour chosen
// (GT3's own colour list), its brake lamps' lenses lit while braking, and dealer pictures drawn from its model with its
// stock rims. The donor (what the file leaves to GT4's data: suspension, brakes, tyre compounds, engine sound, wheels, lamp
// glows, the driver) is the same car on the GT4 disc when it has it, else the GT4 car of the same drive closest in power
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

// A car's lamps by list (head: lit with the lights, tail, brake), their places in the body's frame (m).
using LampPlaces = std::array<std::vector<std::array<float, 3>>, 3>;

// A GT4 car file's lamps (its info block +0x18: three lists of 0x70-byte records, the place at +0x30).
LampPlaces gt4_lamp_places(ByteSpan f) {
    LampPlaces out;
    if (f.size() < 0x20) return out;
    const u32 info = rd32(f, 0x10);
    if (info == 0 || u64(info) + 0x30 > f.size()) return out;
    for (size_t l = 0; l < 3; ++l) {
        const u32 n = rd32(f, info + 0x18 + 8 * l), at = rd32(f, info + 0x1C + 8 * l);
        if (n > 32 || u64(at) + 0x70ull * n > f.size()) continue;
        for (u32 i = 0; i < n; ++i) {
            std::array<float, 3> v;
            std::memcpy(v.data(), f.data() + at + 0x70 * size_t(i) + 0x30, 12);
            out[l].push_back(v);
        }
    }
    return out;
}

// A GT3 car file's lamps (its GTCI section, the file's second: +0x40 three lists of 0x80-byte records, the place at +0x30).
LampPlaces gt3_lamp_places(ByteSpan f) {
    LampPlaces out;
    if (f.size() < 0x18) return out;
    const u32 g = rd32(f, 4), end = rd32(f, 8);
    if (g + 0x58 > f.size() || end < g + 0x58 || end > f.size() || std::memcmp(f.data() + g, "GTCI", 4) != 0) return out;
    for (size_t l = 0; l < 3; ++l) {
        const u32 n = rd32(f, g + 0x40 + 8 * l), at = rd32(f, g + 0x44 + 8 * l);
        if (n > 32 || u64(g) + at + 0x80ull * n > end) continue;
        for (u32 i = 0; i < n; ++i) {
            std::array<float, 3> v;
            std::memcpy(v.data(), f.data() + g + at + 0x80 * size_t(i) + 0x30, 12);
            out[l].push_back(v);
        }
    }
    return out;
}

// How far one car's lamps are from another's (m): for each list, every lamp's distance to the other car's nearest lamp of
// that list, averaged both ways; a list one car has and the other lacks counts 1 m.
float lamp_mismatch(const LampPlaces& a, const LampPlaces& b) {
    float sum = 0;
    int lists = 0;
    auto one_way = [](const std::vector<std::array<float, 3>>& x, const std::vector<std::array<float, 3>>& y) {
        float t = 0;
        for (const auto& p : x) {
            float best = 1e9f;
            for (const auto& q : y)
                best = std::min(best, std::sqrt((p[0] - q[0]) * (p[0] - q[0]) + (p[1] - q[1]) * (p[1] - q[1]) + (p[2] - q[2]) * (p[2] - q[2])));
            t += best;
        }
        return t / float(x.size());
    };
    for (size_t l = 0; l < 3; ++l) {
        if (a[l].empty() && b[l].empty()) continue;
        ++lists;
        sum += a[l].empty() || b[l].empty() ? 1.0f : 0.5f * (one_way(a[l], b[l]) + one_way(b[l], a[l]));
    }
    return lists ? sum / float(lists) : 1.0f;
}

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
    gt3r::Volume* gt4_vol = nullptr;
    std::map<std::string, LampPlaces> gt4_lamps; // GT4 car label -> its lamps (read once, on the first car that asks)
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
// `gt3tool model <iso> wheel/<model> <dir> --gltf` exports a rim (it loads as a mod wheel's rim as it is). GT4 Revisited
// does not yet fit a mod car with its file's [model] wheel (it keeps the donor's), so the rim is also sold at the wheel
// shop under the car's maker (`brand`), as its Car database's "Export wheels to shop" sells a disc car's. Empty when the
// disc has none.
std::string port_rim(const Port& p, const std::string& model, const std::string& label, const std::string& brand) {
    const std::string wl = rim_label("g3_", label);
    std::string files[2];
    const char* dirs[2] = {"menu/wheel/", "wheel/"};
    for (int k = 0; k < 2; ++k)
        try {
            const std::optional<Bytes> data = p.gt3->read(dirs[k] + model);
            if (!data || !gt3r::WheelFile::is_wheel(*data)) continue;
            gt3r::gtm1::Options o;
            o.run.lod = 0;
            o.reflection = true;
            const gt3r::scene::Model rim = gt3r::load_wheel_model(*data, o, model);
            bool any = false, shiny = false;
            for (const gt3r::scene::Mesh& mesh : rim.meshes)
                for (const gt3r::scene::Primitive& q : mesh.primitives)
                    if (mesh.lod == 0) any |= q.index_count >= 3, shiny |= (q.flags & gt3r::scene::kEnvironmentMap) || q.env_kind != 0;
            if (!any) continue;
            const std::string f = "models/" + wl + (k == 0 ? "_menu" : "_race") + ".glb";
            if (gt3r::write_host_file(p.out + "/" + f, rim_glb(rim, shiny))) files[k] = f;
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
    std::string model_file, night_file, rim, picture, thumb, body_note;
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
            gt3r::CarModelOptions o;
            o.lod = 0;
            o.wheels = false;
            o.reflection = false;
            o.resolve_paint = false;
            o.paint = 0;
            gt3r::scene::Model lit;
            o.brake_body = &lit;
            gt3r::scene::Model body = gt3r::load_car_model(*file, o, model);
            o.brake_body = nullptr;
            if (paints.size() >= 2) {
                gt3r::scene::Model p0 = body;
                std::vector<gt3r::scene::Model> others;
                for (u32 k = 1; k < paints.size() && k < 32; ++k) {
                    o.paint = k;
                    others.push_back(gt3r::load_car_model(*file, o, model));
                }
                gt3r::gtm1::ComputedPaint white;
                white.rgb = 0xFFFFFF, white.finish = 0;
                for (const auto& [n, rgb] : paints) white.paint_rgb.push_back(rgb), (void)n;
                o.paint = 0;
                o.computed_paint = white;
                body = gt3r::load_car_model(*file, o, model);
                o.computed_paint.reset();
                mark_paint(body, p0, others);
            }
            tag_lamps(body, lit, true);

            // The car on its stock rims (the dealer pictures, and where its wheels are).
            gt3r::CarModelOptions w;
            w.lod = 0;
            w.reflection = false;
            w.resolve_paint = false;
            w.menu_tyres = true;
            w.wheel_spec = gt3r::wheel_spec_from_database(db, model);
            const gt3r::scene::Model shown = gt3r::load_car_model(*file, w, model);

            // GT3's body frame sits at the car's stock ride height above the road (suspension +0x54, mm: GT3 Revisited
            // moves a glTF body down by it); a glTF body has its origin on the ground (GT4 Revisited moves it down by the
            // donor's ride height). Lifted by it.
            if (const float ride = stock_ride_height(db, c); ride > 0)
                for (gt3r::scene::Mesh& mesh : body.meshes)
                    for (gt3r::scene::Vertex& v : mesh.vertices) v.pos[1] += ride;
            model_file = "models/" + label + ".glb";
            // At night and dusk the tail lamps are on: a second body whose brake-lamp lenses are lit all the time (GT4
            // Revisited lights `lamp_` materials, and draws a body of a mod's own the same braking or not).
            {
                gt3r::scene::Model lit_tails = body;
                bool any = false;
                // A lit lens's picture with its pale reds made deep (the light it gives is white: GT3 Revisited's brake
                // light is red), the ambers as they are; a copy per picture, added once.
                std::map<int, int> red_copy;
                auto reddened = [&](int t) {
                    if (t < 0 || size_t(t) >= lit_tails.textures.size()) return t;
                    auto [it, fresh] = red_copy.try_emplace(t, int(lit_tails.textures.size()));
                    if (fresh) {
                        gt3r::scene::Texture copy = lit_tails.textures[size_t(t)];
                        copy.name += "_lit";
                        for (size_t i = 0; i < copy.rgba.size(); ++i) {
                            const u32 c = copy.rgba[i];
                            const int r = int(c & 255), g = int(c >> 8 & 255), b = int(c >> 16 & 255);
                            if (r > 40 && r * 10 > g * 12 && b * 10 >= g * 9) // (pink and red, not amber or white)
                                copy.rgba[i] = (c & 0xFF0000FFu) | u32(g * 2 / 5) << 8 | u32(b * 2 / 5) << 16;
                        }
                        lit_tails.textures.push_back(std::move(copy));
                    }
                    return it->second;
                };
                for (gt3r::scene::Mesh& mesh : lit_tails.meshes)
                    for (gt3r::scene::Primitive& prim : mesh.primitives)
                        if (std::max({prim.material.lamp_emission[0], prim.material.lamp_emission[1], prim.material.lamp_emission[2]}) > 0) {
                            for (int k = 0; k < 3; ++k) prim.material.emission[k] = 0.6f, prim.material.lamp_emission[k] = 0;
                            prim.texture = reddened(prim.texture);
                            any = true;
                        }
                if (any && gt3r::write_host_file(p.out + "/models/" + label + "_night.glb", gt3r::export_glb(lit_tails)))
                    night_file = "models/" + label + "_night.glb";
            }
            if (!gt3r::write_host_file(p.out + "/" + model_file, gt3r::export_glb(body)))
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
    // The body car: whose wheels, lamps (their glows), shadow and camera places GT4 Revisited gives a body of its own. The
    // same car's where GT4 has it; else the GT4 car whose lamps are nearest this car's own and whose size is nearest, so
    // the glows sit on its lamps and its wheels in its arches (the donor is chosen for how it drives).
    if (!model_file.empty() && !same && p.gt4_vol) {
        const std::optional<Bytes> day = p.gt3->read("cars/day/" + model);
        const LampPlaces mine_lamps = day ? gt3_lamp_places(*day) : LampPlaces{};
        if (!mine_lamps[0].empty() || !mine_lamps[1].empty()) {
            if (p.gt4_lamps.empty())
                for (const Gt4Car& g : *p.gt4)
                    if (const gt3r::Volume::Entry* e = p.gt4_vol->find("car/lod/" + g.model))
                        p.gt4_lamps[g.label] = gt4_lamp_places(p.gt4_vol->read(*e));
            const float len = ch->length_mm * 0.001f, wb = ch->wheelbase_mm * 0.001f;
            const Gt4Car* body = nullptr;
            float best = 1e9f, donor_score = 1e9f;
            for (const Gt4Car& g : *p.gt4) {
                const auto it = p.gt4_lamps.find(g.label);
                if (it == p.gt4_lamps.end()) continue;
                const float score = lamp_mismatch(mine_lamps, it->second) + 2.0f * std::fabs(g.wheelbase - wb) + 0.5f * std::fabs(g.length - len);
                if (&g == donor) donor_score = score;
                if (score < best) best = score, body = &g;
            }
            const auto lamps_off = [&](const Gt4Car* g) {
                const auto it = g ? p.gt4_lamps.find(g->label) : p.gt4_lamps.end();
                return it == p.gt4_lamps.end() ? -1 : int(std::lround(100 * lamp_mismatch(mine_lamps, it->second)));
            };
            if (body && body != donor && best < donor_score - 0.02f) {
                out.set("car", "model", body->label);
                body_note = body->label + " (lamps " + std::to_string(lamps_off(body)) + " cm off; the donor's " +
                            std::to_string(lamps_off(donor)) + " cm)";
            }
        }
    }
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
        if (!night_file.empty()) out.set("model", "eve", night_file), out.set("model", "night", night_file);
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
                               "; GT4's " + donor->label + " lends what the file leaves out (suspension, brakes, compounds, engine sound, wheels, lamps).\n";
    const std::string text = header + out.serialize();
    if (!gt3r::write_host_file(p.out + "/cars/" + label + ".ini", ByteSpan(reinterpret_cast<const u8*>(text.data()), text.size())))
        return fail("could not write the car file");
    std::printf("  %-34s donor %-30s%s %4d PS %5d kg %s%s%s\n", label.c_str(), donor->label.c_str(), same ? " (same car)" : "", int(en->power_ps),
                int(ch->weight_kg), kDrive[drive], model_file.empty() ? "  (donor's body)" : "",
                body_note.empty() ? "" : ("  lamps and wheels of " + body_note).c_str());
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
    p.gt4_vol = vol;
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
