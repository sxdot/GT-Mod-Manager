// gtcarport <GT3 disc> <car mod folder> <out folder>: a car mod of this game (exported cars: cars/<label>.ini with
// their `records`, their models and pictures) as a car mod of GT3 Revisited (its docs/MODDING.md "Adding cars").
//
// Per car: the car file's figures from the car's own rows as sold (CHASSIS, RACINGMODIFY, ENGINE, DRIVETRAIN, GEAR, the
// tires' TIRESIZE rows, the engine's texts), its body as a binary glTF from its race model (painted with its first paint,
// without wheels: its original rim is exported separately), its pictures as PNG at the sizes GT3 Revisited's dealer pages
// use. The donor (what the file leaves to GT3's data: suspension geometry, steering, compounds, brakes, aids, the engine
// sound) is the GT3 car of the same label when the GT3 disc has one, else the GT3 car of the same drive closest in
// power and weight. A maker GT3 lacks gets a makers/<key>.ini with its region.

#ifdef GTCARPORT_LIBRARY
#include <cerrno>
#include <cstdio>
#include <cstring>
#include <dlfcn.h>
#include <unistd.h>
#endif
#include "carport.h"

#include "gt4r/formats/db/car_export.h"
#include "gt4r/formats/db/car_parts.h"
#include "gt4r/formats/model/car_model.h"
#include "gt4r/formats/model/mdls.h"
#include "gt4r/formats/model/model_script.h"
#include "gt4r/race/car_lamps.h"

#include "base/config.h"
#include "base/log.h"
#include "base/file.h"
#include "disc/disc.h"
#include "formats/gs_memory.h"
#include "formats/text/charset.h"
#include "formats/model/gltf.h"
#include "formats/course/course_model.h"
#include "formats/model/gltf_export.h"
#include "formats/png_reader.h"
#include "formats/png_writer.h"
#include "formats/tex1.h"
#include "formats/texture_pack.h"
#include "game/data/car_database.h"

#include "gt4r/disc/disc.h"
#include "gt4r/formats/db/specdb.h"
#include "gt4r/menu/program_tables.h"
#include "gt4r/sim/car_spec.h"
#include "gt4r/sim/equipment.h"
#include "gt4r/sim/program.h"

#include <algorithm>
#include <filesystem>
#include <cctype>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <functional>
#include <map>
#include <optional>
#include <set>
#include <string>
#include <vector>

namespace gt4r::tool {

// ---- shared with gt3togt4.cpp (carport.h) ----

// A file of a mod folder, or nothing when it is not there. (Asked for a missing file, SDL on Android looks for it
// in the app's assets, through Java the converter has not set up: the converter asks only for files that are there.)
std::optional<Bytes> read_file(const std::string& path) {
    if (std::error_code ec; !std::filesystem::is_regular_file(path, ec)) return std::nullopt;
    return gt3r::read_host_file(path);
}
std::optional<gt3r::IniDocument> load_ini(const std::string& path) {
    if (std::error_code ec; !std::filesystem::is_regular_file(path, ec)) return std::nullopt;
    return gt3r::IniDocument::load(path);
}

// A folder's file names (no folders), sorted.
std::vector<std::string> files_in(const std::string& dir) {
    std::vector<std::string> out;
    // A missing folder has none. (Asked to list one, SDL on Android looks for it in the app's assets, through Java the
    // converter has not set up.)
    if (std::error_code ec; !std::filesystem::is_directory(dir, ec)) return out;
    for (const gt3r::HostDirEntry& e : gt3r::host_dir_entries(dir))
        if (!e.dir) out.push_back(e.name);
    return out;
}

u32 rd32(ByteSpan b, size_t o) { return o + 4 <= b.size() ? u32(b[o] | b[o + 1] << 8 | b[o + 2] << 16 | u32(b[o + 3]) << 24) : 0xFFFFFFFFu; }

std::string upper(std::string s) {
    for (char& c : s) c = char(std::toupper(u8(c)));
    return s;
}
std::string fmt(double v, int decimals) {
    char b[32];
    std::snprintf(b, sizeof b, "%.*f", decimals, v);
    return b;
}

// ---- pictures ----

std::optional<Picture> tex1_picture(const std::optional<Bytes>& f) {
    if (!f || !gt3r::Tex1::is_tex1(*f)) return std::nullopt;
    try {
        const gt3r::Tex1 set = gt3r::Tex1::parse(*f);
        if (set.textures.empty()) return std::nullopt;
        gt3r::GsMemory gs;
        set.upload(*f, gs);
        gt3r::Tex1::Image img = set.decode(gs, 0);
        if (!img.width || !img.height) return std::nullopt;
        for (u32& p : img.rgba) { // the GS's alpha (0x80 opaque) as PNG's
            const u32 a = std::min<u32>(255, (p >> 24) * 255 / 128);
            p = (p & 0x00FFFFFFu) | (a << 24);
        }
        return Picture{img.width, img.height, std::move(img.rgba)};
    } catch (const std::exception&) {
        return std::nullopt;
    }
}
std::optional<Picture> read_tex1(const std::string& path) { return tex1_picture(read_file(path)); }
std::optional<Picture> read_png(const std::string& path) {
    const std::optional<Bytes> f = read_file(path);
    if (!f) return std::nullopt;
    try {
        gt3r::PngImage p = gt3r::decode_png(*f);
        return Picture{p.width, p.height, std::move(p.rgba)};
    } catch (const std::exception&) {
        return std::nullopt;
    }
}

// The picture fitted into w x h (its proportions kept, centered) over `fill` (RGBA, R in the low byte), bilinear.
Picture fit(const Picture& src, u32 w, u32 h, u32 fill) {
    Picture out{w, h, std::vector<u32>(size_t(w) * h, fill)};
    const float s = std::min(float(w) / float(src.w), float(h) / float(src.h));
    const float dw = src.w * s, dh = src.h * s, x0 = (w - dw) * 0.5f, y0 = (h - dh) * 0.5f;
    auto texel = [&](int x, int y) { return src.rgba[size_t(std::clamp(y, 0, int(src.h) - 1)) * src.w + size_t(std::clamp(x, 0, int(src.w) - 1))]; };
    for (u32 y = 0; y < h; ++y)
        for (u32 x = 0; x < w; ++x) {
            const float fx = (x + 0.5f - x0) / s - 0.5f, fy = (y + 0.5f - y0) / s - 0.5f;
            if (x + 0.5f < x0 || x + 0.5f > x0 + dw || y + 0.5f < y0 || y + 0.5f > y0 + dh) continue;
            const int ix = int(std::floor(fx)), iy = int(std::floor(fy));
            const float ax = fx - ix, ay = fy - iy;
            const u32 c[4] = {texel(ix, iy), texel(ix + 1, iy), texel(ix, iy + 1), texel(ix + 1, iy + 1)};
            float ch[4] = {};
            for (int k = 0; k < 4; ++k) {
                const float a = float((c[0] >> (8 * k)) & 255) * (1 - ax) + float((c[1] >> (8 * k)) & 255) * ax;
                const float b = float((c[2] >> (8 * k)) & 255) * (1 - ax) + float((c[3] >> (8 * k)) & 255) * ax;
                ch[k] = a * (1 - ay) + b * ay;
            }
            // Over the fill by its alpha.
            const float al = ch[3] / 255.0f;
            u32 px = 0;
            for (int k = 0; k < 3; ++k) px |= u32(std::lround(ch[k] * al + float((fill >> (8 * k)) & 255) * (1 - al))) << (8 * k);
            const float fa = float(fill >> 24) / 255.0f;
            px |= u32(std::lround((al + fa * (1 - al)) * 255)) << 24;
            out.rgba[size_t(y) * w + x] = px;
        }
    return out;
}

bool write_png(const std::string& path, const Picture& p) {
    const Bytes b = gt3r::encode_png(p.w, p.h, p.rgba);
    return gt3r::write_host_file(path, b);
}

namespace {

using gt3r::IniDocument;

// ---- GT3's cars ----

struct Gt3Car {
    std::string label, maker, model;
    int drive = -1;
    float ps = 0, kg = 0;
    // The engine, for its sound: its layout ("L4", "V6", "Rotary"), aspiration ("NA", "TURBO"), cc and sound bank.
    std::string layout, aspiration;
    float cc = 0;
    int sound = -1;
};

// The number in a displacement text ("1998cc", "2.0L"), in cc; 0 when there is none.
float cc_of(const std::string& s) {
    float v = 0;
    bool seen = false;
    for (char c : s) {
        if (std::isdigit(u8(c))) v = v * 10 + float(c - '0'), seen = true;
        else if (seen) break;
    }
    if (seen && v < 20 && s.find('.') != std::string::npos) { // litres
        const size_t dot = s.find('.');
        v = float(std::atof(s.c_str() + (dot > 0 ? dot - 1 : 0)) * 1000);
    }
    return v;
}
// An engine layout's kind and cylinder count ("L4", "I4", "Inline-4" -> "L4"; "Rotary"/"2Rotor" -> "R"), for matching.
std::string engine_kind(std::string s) {
    s = upper(s);
    if (s.find("ROT") != std::string::npos || s.find("ROTOR") != std::string::npos) return "R";
    char kind = 0;
    int cyl = 0;
    for (char c : s) {
        if (!kind && (c == 'L' || c == 'I' || c == 'V' || c == 'W' || c == 'H' || c == 'F')) kind = c == 'I' ? 'L' : c == 'F' ? 'H' : c;
        if (std::isdigit(u8(c))) cyl = cyl * 10 + (c - '0');
    }
    return kind && cyl ? std::string(1, kind) + std::to_string(cyl) : s;
}
bool turbo(const std::string& aspiration) {
    const std::string a = upper(aspiration);
    return a.find("TURBO") != std::string::npos || a.find("SUPER") != std::string::npos || a.find("SC") == 0;
}

// GT3's formula cars (its fictional F1 cars, named by the real ones they are).
bool gt3_formula(const std::string& label) {
    return label.rfind("mclaren_mp4_", 0) == 0 || label.rfind("williams_fw", 0) == 0;
}

std::vector<Gt3Car> gt3_cars(const gt3r::data::CarDatabase& db) {
    using gt3r::data::TableId;
    std::vector<Gt3Car> out;
    for (const gt3r::data::Car& c : db.cars()) {
        Gt3Car g{c.label, c.maker, db.model_of(c)};
        for (size_t i = 0; i < c.parts.size(); ++i) {
            const int t = gt3r::data::kCarPartTables[i];
            if (t == int(TableId::Engine))
                if (auto e = db.engine(c.parts[i])) {
                    g.ps = float(e->power_ps);
                    // (GT3's formula cars list no power: theirs is their torque curve's peak.)
                    for (size_t k = 0; !e->power_ps && k < e->rpm.size() && k < e->torque.size(); ++k)
                        g.ps = std::max(g.ps, e->torque[k] * float(e->rpm[k]) / 716.2f);
                    g.layout = e->layout, g.aspiration = e->aspiration, g.cc = cc_of(e->displacement), g.sound = e->sound_id;
                }
            if (t == int(TableId::Chassis))
                if (auto ch = db.chassis(c.parts[i])) g.kg = float(ch->weight_kg);
            if (t == int(TableId::Drivetrain))
                if (auto d = db.drivetrain(c.parts[i])) g.drive = d->drive_type;
        }
        // (The disc's test cars, sample<n>, are no donors: no dealer sells them.)
        if (g.ps > 0 && g.kg > 0 && g.drive >= 0 && g.label.rfind("sample", 0) != 0) out.push_back(std::move(g));
    }
    return out;
}

// A maker's dealer region on GT3 Revisited's map, from a country code (ISO 3166, as this game's maker files have them).
std::string region_of_country(const std::string& code) {
    static const std::map<std::string, std::string> k = {{"JP", "jp"}, {"US", "us"}, {"CA", "us"}, {"DE", "gr"}, {"AT", "gr"},
                                                         {"FR", "fr"}, {"IT", "it"}, {"GB", "uk"}, {"UK", "uk"}, {"BE", "bel"},
                                                         {"NL", "bel"}, {"SE", "gr"}, {"ES", "fr"}, {"AU", "aus"}, {"KR", "jp"}};
    const auto it = k.find(upper(code));
    return it == k.end() ? "us" : it->second;
}
// The region of a maker known by name when its mod brings no maker file (a maker of this game's disc GT3 lacks): the
// region of the country it comes from, or the nearest one GT3 Revisited's map has (jp, us, gr, fr, it, uk, bel, aus).
std::string region_of_maker(const std::string& maker) {
    static const std::map<std::string, std::string> k = {
        // Japan, and Korea nearest to it
        {"ASL", "jp"}, {"DAIHATSU", "jp"}, {"DOME", "jp"}, {"HYUNDAI", "jp"}, {"INFINITI", "jp"}, {"ISUZU", "jp"},
        {"LEXUS", "jp"}, {"POLYPHONY DIGITAL", "jp"}, {"PROTO MOTORS", "jp"}, {"SCION", "jp"}, {"SUBARU", "jp"},
        {"SUZUKI", "jp"}, {"TOMMY KAIRA", "jp"}, {"ACURA", "jp"},
        // the United States
        {"BUICK", "us"}, {"CADILLAC", "us"}, {"CALLAWAY", "us"}, {"CHAPARRAL", "us"}, {"DMC", "us"}, {"EAGLE", "us"},
        {"JAY LENO", "us"}, {"MERCURY", "us"}, {"NIKE", "us"}, {"PANOZ", "us"}, {"PLYMOUTH", "us"}, {"PONTIAC", "us"},
        {"SALEEN", "us"},
        // the United Kingdom
        {"AC CARS", "uk"}, {"ASTON MARTIN", "uk"}, {"BENTLEY", "uk"}, {"CATERHAM", "uk"}, {"GINETTA", "uk"}, {"JAGUAR", "uk"},
        {"JENSEN", "uk"}, {"LAND ROVER", "uk"}, {"LOTUS", "uk"}, {"MARCOS", "uk"}, {"MG", "uk"}, {"MINI", "uk"},
        {"TRIUMPH", "uk"}, {"TVR", "uk"}, {"VAUXHALL", "uk"},
        // France, and Spain nearest to it
        {"ALPINE", "fr"}, {"BUGATTI", "fr"}, {"CITROËN", "fr"}, {"CITROEN", "fr"}, {"HOMMELL", "fr"}, {"PEUGEOT", "fr"},
        {"RENAULT", "fr"}, {"SEAT", "fr"},
        // Italy
        {"ALFA ROMEO", "it"}, {"AUTOBIANCHI", "it"}, {"CIZETA", "it"}, {"FERRARI", "it"}, {"FIAT", "it"},
        {"LAMBORGHINI", "it"}, {"LANCIA", "it"}, {"MASERATI", "it"},
        // Germany, and Sweden nearest to it
        {"AUDI", "gr"}, {"BMW", "gr"}, {"MERCEDES-BENZ", "gr"}, {"OPEL", "gr"}, {"PORSCHE", "gr"}, {"VOLKSWAGEN", "gr"},
        {"VOLVO", "gr"}, {"KOENIGSEGG", "gr"}, {"SAAB", "gr"},
        // the Netherlands, with Belgium
        {"SPYKER", "bel"},
        // Australia
        {"FORD AUSTRALIA", "aus"}, {"FPV", "aus"}, {"HSV", "aus"}, {"HOLDEN", "aus"}};
    const auto it = k.find(upper(maker));
    return it == k.end() ? "us" : it->second;
}

// The maker's name for a GT4 maker key (the GT4 program's names: "ALFAROMEO", "MG_MINI"), spelled as Gran Turismo 3
// spells the makers it has; a car GT4 files under no maker (or "NOTHING") is placed by its name.
std::string gt4_maker_name(const std::string& key, const std::string& car_name) {
    static const std::map<std::string, std::string> k = {
        {"AC", "AC Cars"}, {"ALFAROMEO", "Alfa Romeo"}, {"ASTONMARTIN", "Aston Martin"}, {"AU_FORD", "Ford Australia"},
        {"AUTOBIANCHI", "Autobianchi"}, {"BENTLEY", "Bentley"}, {"BUICK", "Buick"}, {"CADILLAC", "Cadillac"},
        {"CALLAWAY", "Callaway"}, {"CATERHAM", "Caterham"}, {"CITROEN", "Citroën"}, {"CIZETA", "Cizeta"}, {"DOME", "Dome"},
        {"EAGLE", "Eagle"}, {"GINETTA", "Ginetta"}, {"HOLDEN", "Holden"}, {"HOMMELL", "Hommell"}, {"HYUNDAI", "Hyundai"},
        {"INFINITI", "Infiniti"}, {"ISUZU", "Isuzu"}, {"JAYLENO", "Jay Leno"}, {"JENSEN", "Jensen"}, {"LANDROVER", "Land Rover"},
        {"LEXUS", "Lexus"}, {"MARCOS", "Marcos"}, {"MERCEDES", "Mercedes-Benz"}, {"MERCURY", "Mercury"}, {"MG_MINI", "MG"},
        {"NIKE", "Nike"}, {"PANOZ", "Panoz"}, {"PLYMOUTH", "Plymouth"}, {"POLYPHONY", "Polyphony Digital"},
        {"PONTIAC", "Pontiac"}, {"SALEEN", "Saleen"}, {"SCION", "Scion"}, {"SPYKER", "Spyker"}, {"TOMMYKAIRA", "Tommy kaira"},
        {"TRIUMPH", "Triumph"}, {"VOLVO", "Volvo"}};
    const std::string up = upper(key);
    if (up.empty() || up == "NOTHING") {
        static const std::pair<const char*, const char*> by_name[] = {
            {"ALPINE", "Alpine"}, {"CHAPARRAL", "Chaparral"}, {"PROTO MOTORS", "Proto Motors"}, {"SILEIGHTY", "NISSAN"}};
        const std::string name = upper(car_name);
        for (const auto& [prefix, maker] : by_name)
            if (name.rfind(prefix, 0) == 0) return maker;
        return key;
    }
    const auto it = k.find(up);
    return it == k.end() ? key : it->second;
}

// A tire size as GT3 Revisited takes it (width 100-1275 mm and aspect 5-100, multiples of 5; rim 10-30 in): a size outside
// those (the oldest cars' narrow tires on tall rims) becomes the nearest one there of about the same diameter.
std::string gt3_tire(const std::string& size) {
    int w = 0, a = 0, d = 0;
    if (std::sscanf(size.c_str(), "%d/%dR%d", &w, &a, &d) != 3 || w <= 0 || a <= 0 || d <= 0) return size;
    const double diameter = d * 25.4 + 2.0 * w * a / 100.0;
    const int w2 = std::clamp((w + 2) / 5 * 5, 100, 1275), d2 = std::clamp(d, 10, 30);
    const double sidewall = std::max(0.0, (diameter - d2 * 25.4) / 2);
    const int a2 = std::clamp(int(std::lround(sidewall * 100.0 / w2 / 5.0)) * 5, 5, 100);
    return std::to_string(w2) + "/" + std::to_string(a2) + "R" + std::to_string(d2);
}

// ---- the body ----

// The body's paints (GT4's colours or liveries of the car): its car file's own paint file, else the .pat beside it.
u32 body_paints(ByteSpan file, ByteSpan pat) {
    try {
        const car::CarFile c = car::CarFile::parse(file);
        if (c.body_paint && c.body_paint < file.size()) pat = file.subspan(c.body_paint);
    } catch (const std::exception&) {
        return 0;
    }
    return car::paint_count(pat);
}

// The car's body as a race draws it standing (docs/formats/model.md "Cars"): model 0 of the body set with its first paint, the
// draw program's switches settled as the race settles them: brake lamps off, headlamps off, the shapes drawn in a wheel's
// frame (brake discs and calipers, 11-18) and the other per-part frames (20-39) left out, the spoiler as built.
gt3r::scene::Model build_body(ByteSpan file, ByteSpan pat, const std::string& name, bool brake = false, int lamp_level = 0, int wheel = -1,
                              u32 paint = 0) {
    const car::CarFile c = car::CarFile::parse(file);
    if (c.body_paint && c.body_paint < file.size()) pat = file.subspan(c.body_paint);
    constexpr int kSkip = 99; // a value no switch has a case for: the construct is left out
    mdls::Options mo;
    mo.model = 0;
    mo.lod = 0;
    mo.scene.resolve_callbacks = true;
    mo.scene.callback_default = 0;
    mo.scene.callback_values[0] = brake ? 1 : 0; // brake lamps
    mo.scene.callback_values[7] = lamp_level;
    for (u16 id = 11; id <= 18; ++id) mo.scene.callback_values[id] = kSkip;
    for (u16 id = 20; id <= 39; ++id) mo.scene.callback_values[id] = kSkip;
    mo.scene.callback_values[47] = 0; // the spoiler as built
    if (wheel >= 0) mo.scene.callback_values[u16(11 + wheel)] = 0, mo.scene.only_inside = 11 + wheel; // that wheel's frame alone
    if (wheel <= -20) mo.scene.callback_values[u16(-wheel)] = 0, mo.scene.only_inside = -wheel; // a suspension link's
    // As GT4 Revisited draws its cars: the programs' alpha test cuts holes (arches, grilles, wiper strips) out of opaque
    // surfaces, so their hidden texels (often a loud keyed colour) never show.
    gt3r::gtm1::Options go;
    go.program_alpha_test = true;
    go.weighted_reflection = true; // (as GT4 Revisited: reflection passes as such, which the export leaves out)
    go.gs_mip_levels = true;
    go.node = 0;
    go.run.lod = 0;
    const Bytes painted = car::paint_count(pat) ? car::apply_paint(file.subspan(c.body), pat, paint < car::paint_count(pat) ? paint : 0) : Bytes();
    const ByteSpan body = painted.empty() ? file.subspan(c.body) : ByteSpan(painted);
    // A scripted body's registers as GT4 Revisited settles them for a still draw (the brake lamps' lenses, and on some
    // cars moving parts such as a folding roof).
    try {
        const mdls::Script script = mdls::Script::parse(body);
        const std::pair<std::string, float> hosts[] = {
            {"brake", brake ? 1.0f : 0.0f}, {"taillamp", brake ? 1.0f : 0.0f}, {"timezone", float(lamp_level)}};
        mo.scene.registers = mdls::still_registers(script, hosts);
    } catch (const std::exception&) {
    }
    gt3r::scene::Model m = mdls::build_model(body, go, mo.scene, name);
    m.name = name;
    return m;
}

// The surfaces GT4 draws a reflection pass over (the pass repeats them with the environment map; the export leaves passes out)
// as paint, which GT3 Revisited lights as a car's paint and reflects (docs/MODDING.md "Car models"); blended ones stay glass.
void mark_reflective(gt3r::scene::Model& m) {
    auto key = [](const gt3r::scene::Mesh& mesh, u32 i) {
        long k[3];
        for (int a = 0; a < 3; ++a) {
            float c = 0;
            for (int v = 0; v < 3; ++v) c += mesh.vertices[mesh.indices[i + u32(v)]].pos[a];
            k[a] = std::lround(c / 3 * 200); // 5 mm cells
        }
        return std::to_string(k[0]) + "," + std::to_string(k[1]) + "," + std::to_string(k[2]);
    };
    std::set<std::string> shone;
    for (const gt3r::scene::Mesh& mesh : m.meshes)
        for (const gt3r::scene::Primitive& p : mesh.primitives)
            if ((p.flags & gt3r::scene::kEnvironmentMap) || p.env_kind != 0)
                for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3) shone.insert(key(mesh, i));
    for (gt3r::scene::Mesh& mesh : m.meshes)
        for (gt3r::scene::Primitive& p : mesh.primitives) {
            if ((p.flags & gt3r::scene::kEnvironmentMap) || p.env_kind != 0) continue;
            if (p.material.valid && (p.material.lamp_emission[0] > 0 || p.material.emission[0] > 0.5f)) continue; // a lamp's lens
            u32 hit = 0, all = 0;
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3, ++all) hit += shone.count(key(mesh, i)) ? 1 : 0;
            const bool reflected = all && hit * 2 >= all;
            if (p.flags & (gt3r::scene::kAlphaBlend | gt3r::scene::kAdditive)) {
                // Windows get a reflection pass; blended stickers, lamp lenses, wiper blades and glare streaks do not.
                // Those export as plain see-through surfaces ("mat"), since GT3 Revisited's glass would lay its own
                // reflection over them (a film over the windscreen's banner and wipers).
                const auto& em = p.material.emission;
                const auto& le = p.material.lamp_emission;
                const bool lamp = std::max({em[0], em[1], em[2]}) > 0.5f || std::max({le[0], le[1], le[2]}) > 0;
                if (!reflected && !lamp) p.material.valid = false;
                continue;
            }
            if (reflected) p.flags |= gt3r::scene::kTintable;
        }
}

// GT4's paint is its texture plus an additive reflection pass weighted by the texel's alpha (its reflectivity,
// docs/formats/car_model.md); the base textures alone are about half as bright as the car looks (a gold Altezza came out
// olive, white cars grey). GT3 Revisited's own paint reflection is weaker, so the pass's light is baked into copies of
// the paint textures (copies: trim sharing a texture keeps it as it is). It scales each colour rather than adding white,
// so saturated paints keep their colour (an added grey washed the Supra's blue out to lavender).
constexpr int kBakedReflection = 128; // the gain at full reflectivity, in 256ths over 1 (128: x1.5)
void bake_reflection(gt3r::scene::Model& m) {
    std::map<int, int> copies;
    for (gt3r::scene::Mesh& mesh : m.meshes)
        for (gt3r::scene::Primitive& p : mesh.primitives) {
            if (!(p.flags & gt3r::scene::kTintable) || p.texture < 0 || size_t(p.texture) >= m.textures.size()) continue;
            auto [it, fresh] = copies.try_emplace(p.texture, int(m.textures.size()));
            if (fresh) {
                gt3r::scene::Texture t = m.textures[size_t(p.texture)];
                std::vector<u32> px(t.rgba.begin(), t.rgba.end());
                for (u32& c : px) {
                    const u32 a = c >> 24, gain = 256 + kBakedReflection * a / 255;
                    u32 out = c & 0xFF000000u;
                    for (int k = 0; k < 3; ++k) out |= std::min<u32>(255, ((c >> (8 * k)) & 0xFF) * gain / 256) << (8 * k);
                    c = out;
                }
                t.rgba = std::move(px);
                t.name += "_lit";
                m.textures.push_back(std::move(t));
            }
            p.texture = it->second;
        }
}

} // namespace


namespace {

// ---- one car ----

struct Rows {
    const db::CarRecords& rec;
    ByteSpan row(const std::string& table, u32 id) const {
        for (const db::CarRecords::Row& r : rec.rows)
            if (r.id == id && r.table == table && !r.bytes.empty()) return r.bytes;
        return {};
    }
    ByteSpan row_labeled(const std::string& table, const std::string& label) const {
        for (const db::CarRecords::Row& r : rec.rows)
            if (r.label == label && r.table == table && !r.bytes.empty()) return r.bytes;
        return {};
    }
};

struct Port {
    std::string src, out;                      // the mod's folder, the new mod's
    const std::vector<Gt3Car>* gt3 = nullptr;
    const gt3r::Volume* vol = nullptr;            // the GT3 disc's files
    std::map<std::string, std::string> gt3_makers; // upper-case -> GT3's spelling
    std::map<std::string, IniDocument> maker_files; // the source mod's makers, by upper-case name
    std::map<std::string, std::string> makers_needed; // upper-case -> its name, for makers/<key>.ini
    struct Priced { std::string maker; int year; int price; };
    std::vector<Priced> priced; // the source's cars that have prices
    bool disc_cars = false; // GT4's own cars, which the player chose: all on sale
    // A computed gearbox's ratios (GT4 makes them from the gearbox's slider when the car is bought, so its GEAR row holds
    // none), by the car's label: forward gears, final drive and reverse, as the game makes them for the car as sold.
    struct Gears { std::vector<double> forward; double final_drive = 0, reverse = 0; };
    std::map<std::string, Gears> computed_gears;
    // The GT4 disc's files, for its makers' logos (GT4's own cars only: a mod's makers bring theirs).
    std::function<std::optional<Bytes>(const std::string&)> gt4_read;
    int ported = 0, failed = 0;
};
using Priced = Port::Priced;


} // namespace

// One mesh per part, its vertices in the order the part first draws them; everything else is as export_glb writes it.
Bytes compact_glb(const gt3r::scene::Model& m, bool rim) {
    gt3r::scene::Model out;
    out.name = m.name;
    out.textures = m.textures;
    for (const gt3r::scene::Mesh& mesh : m.meshes)
        for (const gt3r::scene::Primitive& p : mesh.primitives) {
            if (p.index_count == 0 || p.first_index + u64(p.index_count) > mesh.indices.size()) continue;
            gt3r::scene::Mesh part;
            part.name = mesh.name;
            part.lod = mesh.lod;
            part.node = mesh.node;
            part.transform = mesh.transform;
            std::map<u32, u32> placed; // the mesh's vertex -> the part's
            for (u32 i = 0; i < p.index_count; ++i) {
                const u32 v = mesh.indices[p.first_index + i];
                const auto [it, fresh] = placed.emplace(v, u32(part.vertices.size()));
                if (fresh) part.vertices.push_back(mesh.vertices.at(v));
                part.indices.push_back(it->second);
            }
            part.primitives.push_back(p);
            part.primitives.back().first_index = 0;
            out.meshes.push_back(std::move(part));
        }
    out.compute_bounds();
    gt3r::GlbExportOptions options;
    options.rim = rim;
    return gt3r::export_glb(out, options);
}

// A wheel's rim as a mod wheel's glTF rim (the shared engine's MODDING.md "The rim model"; as gt3tool's --gltf export of
// a rim names its materials for the rim loader): its blended surfaces are see-through spokes ("mat_", not "glass_"), and
// a rim that draws reflection passes has its opaque surfaces "chrome_", which the loader gives a shine and
// reflections of their own.
Bytes rim_glb(const gt3r::scene::Model& rim) {
    // Use the engine's rim exporter: it retains sampling/draw state and names transparent
    // spokes and reflective metal correctly, without treating them as body glass or paint.
    return compact_glb(rim, true);
}

// A mod wheel's label for a car's own rim: up to 32 lower-case letters, digits and "_" (the engine's mod wheel labels),
// `prefix` and the car's label, shortened with a check sum of the whole when too long.
std::string rim_label(const std::string& prefix, const std::string& car) {
    std::string l = prefix + car;
    if (l.size() <= 32) return l;
    u32 h = 2166136261u;
    for (char c : car) h = (h ^ u8(c)) * 16777619u;
    char tail[8];
    std::snprintf(tail, sizeof tail, "_%06x", h & 0xFFFFFFu);
    return l.substr(0, 32 - 7) + tail;
}

namespace {

std::string tire_text(ByteSpan size) {
    const std::optional<db::TireSize> t = db::TireSize::read(size);
    if (!t || !t->width_mm || !t->aspect || t->rim_inches <= 0) return {};
    const bool whole = std::fabs(t->rim_inches - std::round(t->rim_inches)) < 0.01f;
    return std::to_string(t->width_mm) + "/" + std::to_string(t->aspect) + "R" + fmt(t->rim_inches, whole ? 0 : 1);
}

// Prices for the cars GT4 sells for none (its concept and prize cars), chosen beside the cars like them that it does sell.
// Every car the player brings across is on sale.
constexpr std::pair<const char*, int> kPrizePrices[] = {
    {"acura_dnx_02_", 90000}, {"acura_hsc_04_", 85000}, {"camaro_irocz_88_", 40000}, {"cien_dmv_02_", 250000},
    {"clix_concept_01_", 20000}, {"concept_s2_03_", 25000}, {"cz3_tar_tmv_01_", 60000}, {"dome_zero_78_", 150000},
    {"ford_gt_concept_dmv_02_", 150000}, {"gsx_r_4_tmv_01_", 60000}, {"gtr_concept_tmv_01_", 120000},
    {"hcd6_concept_01_", 40000}, {"hsr2_concept_89_", 100000}, {"i_concept_03_", 15000}, {"infiniti_fx45_dmv_02_", 50000},
    {"kusabi_concept_03_", 25000}, {"land_range_stormer_04_", 80000}, {"lemans_quattro_03_", 200000},
    {"mazda6_tmv_01_", 30000}, {"mazdaspeed_6_05_", 28000}, {"model_t_tourer_15_", 20000},
    {"motor_carriage_886_", 500000}, {"mtr_gmv_04_", 300000}, {"nuvolari_quattro_03_", 150000},
    {"patent_motor_wagen_886_", 500000}, {"mazda_suv_concept_05_", 35000}, {"pikespeak_quattro_03_", 150000},
    {"rx8_tmv_01_", 35000}, {"rsc_tmv_01_", 60000}, {"rx8_concept_01_", 35000}, {"silverado_sst_02_", 40000},
    {"solstice_dmv_02_", 30000}, {"sunfire_gxp_02_", 25000}, {"viper_gtsr_00_", 150000}, {"w12_tmv_01_", 250000},
    {"nike_one_04_", 1000000}, {"nsx_r_01_", 120000},
};

// The car's price: its own; else the one chosen above; else that of the car of the same maker nearest its year that has
// one; else 100 Cr.
std::string price_for(const Port& p, const std::string& label, const std::string& own, const std::string& maker, int year) {
    if (std::atoi(own.c_str()) > 0) return own;
    for (const auto& [stem, price] : kPrizePrices)
        if (label.rfind(stem, 0) == 0) return std::to_string(price);
    int best = 0, nearest = 1 << 30;
    for (const Priced& c : p.priced)
        if (c.maker == maker && std::abs(c.year - year) < nearest) nearest = std::abs(c.year - year), best = c.price;
    return std::to_string(best > 0 ? best : 100);
}

// An open-wheel car's parts that move with its wheels (docs/formats/model.md "Car info", "The car's callback"): what
// the body's program draws in each wheel's frame (callbacks 11-14: uprights, a Caterham's cycle wings, brake discs and
// calipers) and in each suspension link's (20-35: wishbones, push rods, springs), placed as the car stands, with the
// wheels straight. GT3 Revisited draws a glTF body still, so they stay with the body. Cars without suspension links
// (all but a few) leave these to GT3 Revisited's wheels.
void add_open_wheel_parts(gt3r::scene::Model& body, ByteSpan carf, ByteSpan pat, const std::string& name, const db::Chassis& ch,
                          const float tire_radius[2], float ride_front, float ride_rear, u32 paint = 0) {
    auto f32 = [&](size_t o) { float v; std::memcpy(&v, carf.data() + o, 4); return v; };
    if (carf.size() < 0x20) return;
    const u32 info = rd32(carf, 0x10);
    if (info == 0 || u64(info) + 0x50 > carf.size()) return;
    const u32 n = std::min<u32>(rd32(carf, info + 0x48), 16), at = rd32(carf, info + 0x4C);
    if (n == 0 || u64(at) + 0x38ull * n > carf.size()) return;
    using V = std::array<float, 3>;
    auto sub = [](V a, V b) { return V{a[0] - b[0], a[1] - b[1], a[2] - b[2]}; };
    auto dot = [](V a, V b) { return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]; };
    auto unit = [&](V a) { const float l = std::sqrt(dot(a, a)); return l > 1e-6f ? V{a[0] / l, a[1] / l, a[2] / l} : V{1, 0, 0}; };
    auto cross = [](V a, V b) { return V{a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]}; };
    // A frame: its origin and axes in the body's frame.
    struct Frame { V o{0, 0, 0}, x{1, 0, 0}, y{0, 1, 0}, z{0, 0, 1}; };
    auto apply = [](const Frame& f, V p) {
        return V{f.o[0] + f.x[0] * p[0] + f.y[0] * p[1] + f.z[0] * p[2], f.o[1] + f.x[1] * p[0] + f.y[1] * p[1] + f.z[1] * p[2],
                 f.o[2] + f.x[2] * p[0] + f.y[2] * p[1] + f.z[2] * p[2]};
    };
    // Wheel i's frame (0 front left ... 3 rear right; the left at -x, the front at -z): the hub, then out to the tire's
    // outer face; the body's frame has y = 0 at the ride height.
    Frame wheel[4];
    for (int i = 0; i < 4; ++i) {
        const int axle = i / 2;
        const float half = ch.outer_width_mm[axle] * 0.0005f;
        wheel[i].o = {(i & 1) ? half : -half, tire_radius[axle] - (axle == 0 ? ride_front : ride_rear),
                      (axle == 0 ? -1.0f : 1.0f) * ch.wheelbase_mm * 0.0005f};
    }
    std::vector<Frame> link(n);
    for (u32 l = 0; l < n; ++l) {
        V pt[3];
        for (int k = 0; k < 3; ++k) {
            const size_t r = at + 0x38ull * l + 0x10ull * size_t(k);
            const V p{f32(r), f32(r + 4), f32(r + 8)};
            const int kind = int(int16_t(u16(carf[r + 12] | carf[r + 13] << 8))), index = int(int16_t(u16(carf[r + 14] | carf[r + 15] << 8)));
            pt[k] = kind == 1 && index >= 0 && index < 4 ? apply(wheel[index], p) : kind == 2 && index >= 0 && u32(index) < l ? apply(link[size_t(index)], p) : p;
        }
        Frame& f = link[l];
        f.o = pt[0], f.x = unit(sub(pt[1], pt[0]));
        V up = sub(pt[2], pt[0]);
        const float along = dot(up, f.x);
        f.y = unit(V{up[0] - f.x[0] * along, up[1] - f.x[1] * along, up[2] - f.x[2] * along});
        f.z = cross(f.x, f.y);
    }
    auto place = [&](int part, const Frame& f) {
        gt3r::scene::Model m = build_body(carf, pat, name, false, 0, part, paint);
        bool any = false;
        for (gt3r::scene::Mesh& mesh : m.meshes) {
            std::erase_if(mesh.primitives, [](const gt3r::scene::Primitive& q) { return (q.flags & gt3r::scene::kAdditive) != 0; }); // the discs' glow
            any |= !mesh.primitives.empty();
            for (gt3r::scene::Vertex& v : mesh.vertices) {
                const V p = apply(f, {v.pos[0], v.pos[1], v.pos[2]});
                const V nn{f.x[0] * v.normal[0] + f.y[0] * v.normal[1] + f.z[0] * v.normal[2], f.x[1] * v.normal[0] + f.y[1] * v.normal[1] + f.z[1] * v.normal[2],
                           f.x[2] * v.normal[0] + f.y[2] * v.normal[1] + f.z[2] * v.normal[2]};
                for (int k = 0; k < 3; ++k) v.pos[k] = p[size_t(k)], v.normal[k] = nn[size_t(k)];
            }
        }
        if (any) gt3r::course::append_model(body, std::move(m));
    };
    for (int i = 0; i < 4; ++i) place(i, wheel[i]);
    for (u32 l = 0; l < n; ++l) place(-int(20 + l), link[l]);
}

void add_wheel_parts(gt3r::scene::Model& rim, gt3r::scene::Model discs, float unit) {
    using namespace gt3r::scene;
    // The brake disc: what the body's program draws in the right front wheel's frame (metres from the hub at the tire's outer
    // face, in along +x: mirrored here, the rim's outer side being +x), the parts round the axle. The caliper stays out: it would turn with the wheel.
    const int first = int(rim.textures.size());
    bool any = false;
    for (Mesh& mesh : discs.meshes) {
        if (mesh.lod != 0) continue;
        std::erase_if(mesh.primitives, [&](const Primitive& q) {
            if ((q.flags & (kAdditive | kEnvironmentMap)) || q.index_count < 3) return true;
            float lo[3] = {1e9f, 1e9f, 1e9f}, hi[3] = {-1e9f, -1e9f, -1e9f};
            for (u32 i = q.first_index; i < q.first_index + q.index_count && i < mesh.indices.size(); ++i)
                for (int k = 0; k < 3; ++k)
                    lo[k] = std::min(lo[k], mesh.vertices[mesh.indices[i]].pos[k]), hi[k] = std::max(hi[k], mesh.vertices[mesh.indices[i]].pos[k]);
            const float r = std::max(hi[1] - lo[1], hi[2] - lo[2]) / 2;
            return r < 0.04f || r > unit || std::fabs(hi[1] + lo[1]) / 2 > 0.12f * r || std::fabs(hi[2] + lo[2]) / 2 > 0.12f * r;
        });
        if (mesh.primitives.empty()) continue;
        for (Primitive& q : mesh.primitives)
            if (q.texture >= 0) q.texture += first;
        for (Vertex& v : mesh.vertices) {
            for (float& c : v.pos) c /= unit;
            v.pos[0] = -v.pos[0], v.normal[0] = -v.normal[0];
            u32 c = v.color & 0xFF000000u; // (0x80 = 1.0 on the PS2, 255 in a glTF)
            for (int k = 0; k < 24; k += 8) c |= std::min<u32>(255, ((v.color >> k) & 0xFF) * 2) << k;
            v.color = c;
        }
        for (const Primitive& q : mesh.primitives)
            for (u32 i = q.first_index; i + 2 < q.first_index + q.index_count && i + 2 < mesh.indices.size(); i += 3)
                std::swap(mesh.indices[i + 1], mesh.indices[i + 2]);
        any = true;
        rim.meshes.push_back(std::move(mesh));
    }
    if (any) rim.textures.insert(rim.textures.end(), discs.textures.begin(), discs.textures.end());
}

// The tire's wall from the rim (radius `inner`) out to where GT3 Revisited's tire begins (1), facing +x.
void add_tire_wall(gt3r::scene::Model& rim, float inner) {
    using namespace gt3r::scene;
    if (inner > 0.995f) return;
    Texture t;
    t.name = "tire_wall", t.width = t.height = 4, t.rgba = std::vector<u32>(16, 0xFF1F1E1Eu);
    Mesh mesh;
    mesh.name = "tire_wall";
    constexpr int kSides = 36;
    for (int i = 0; i <= kSides; ++i)
        for (int ring = 0; ring < 2; ++ring) {
            const float a = float(i) * 6.2831853f / kSides, r = ring ? 1.03f : inner - 0.03f;
            Vertex v;
            v.pos[0] = ring ? 0.012f : -0.02f, v.pos[1] = r * std::cos(a), v.pos[2] = r * std::sin(a);
            v.normal[0] = 1, v.normal[1] = v.normal[2] = 0;
            v.uv[0] = v.uv[1] = 0.5f;
            v.color = 0xFFFFFFFFu;
            mesh.vertices.push_back(v);
        }
    for (u32 i = 0; i < u32(kSides); ++i)
        for (u32 k : {2 * i, 2 * i + 1, 2 * i + 3, 2 * i, 2 * i + 3, 2 * i + 2}) mesh.indices.push_back(k);
    Primitive p;
    p.texture = int(rim.textures.size()), p.index_count = u32(mesh.indices.size());
    p.flags = kAlphaTest; // (a rim's opaque shapes are polished metal to the rim loader)
    p.material.valid = true;
    for (int k = 0; k < 3; ++k) p.material.ambient[k] = p.material.diffuse[k] = 1;
    mesh.primitives.push_back(p);
    rim.textures.push_back(std::move(t));
    rim.meshes.push_back(std::move(mesh));
}

// The GT4 car's own rim as a mod wheel of GT3 Revisited's (wheels/<label>.ini, models/<label>.glb; docs/MODDING.md
// "Adding wheels"), for its car file's [model] wheel: the car file's wheel set, model 0 (the front left wheel; the game
// mirrors it for the right), its nearest level with its still face (outside slot 2), as GT4 Revisited draws it. GT4's
// wheel models are in the frame the engine's rims are (units of the rim's radius, the outer face at x = 0 towards -x), so
// the glTF export is a rim the engine loads as it is. Not for sale: only the car wears it. Empty when there is none.
//
// Sizes: a unit is the rim's radius in GT4, and in GT3 Revisited the tire's less three quarters of its sidewall (its tires'
// bead), a quarter of the sidewall more. `scale` is the one over the other; the ring between is the tire's wall.
std::string port_rim(const Port& p, ByteSpan carf, ByteSpan pat, const std::string& label, float scale, float unit) {
    try {
        const car::CarFile c = car::CarFile::parse(carf);
        if (!c.wheel || c.wheel >= carf.size()) return {};
        const ByteSpan set = carf.subspan(c.wheel);
        mdls::Scene ws;
        ws.resolve_callbacks = true;
        // Follow each LOD's own still-face switch, including sets whose face is not set 3.
        ws.wheel_face = 0;
        ws.outside_sets[mdls::kWheelFaceSlot] = mdls::kWheelFaceSet;
        gt3r::gtm1::Options o;
        o.program_alpha_test = true;
        o.weighted_reflection = true;
        o.gs_mip_levels = true;
        o.node = 0;
        o.run.lod = 0;
        gt3r::scene::Model rim = mdls::build_model(set, o, ws, "wheel");
        bool any = false;
        for (gt3r::scene::Mesh& mesh : rim.meshes) {
            if (mesh.lod != 0) mesh.indices.clear();
            for (const gt3r::scene::Primitive& q : mesh.primitives) {
                any |= mesh.lod == 0 && q.index_count >= 3;
            }
        }
        if (!any) return {};
        // GT4 lays its reflection over the spokes; GT3 Revisited only over a rim's opaque metal. The pass's light goes in the
        // see-through surfaces' pictures, as bake_reflection does for the paint.
        bool shiny = false;
        for (const gt3r::scene::Mesh& mesh : rim.meshes)
            for (const gt3r::scene::Primitive& q : mesh.primitives) shiny |= (q.flags & gt3r::scene::kEnvironmentMap) || q.env_kind != 0;
        std::map<int, int> copies;
        float reach = 0;
        for (gt3r::scene::Mesh& mesh : rim.meshes) {
            for (gt3r::scene::Primitive& q : mesh.primitives) {
                if (mesh.lod != 0 || (q.flags & gt3r::scene::kEnvironmentMap) || q.env_kind != 0) continue;
                if (!shiny || !(q.flags & (gt3r::scene::kAlphaBlend | gt3r::scene::kAlphaTest)) || q.texture < 0 || size_t(q.texture) >= rim.textures.size())
                    continue;
                const auto [it, fresh] = copies.try_emplace(q.texture, int(rim.textures.size()));
                if (fresh) {
                    gt3r::scene::Texture t = rim.textures[size_t(q.texture)];
                    std::vector<u32> px(t.rgba.begin(), t.rgba.end());
                    for (u32& c : px) {
                        u32 out = c & 0xFF000000u;
                        for (int k = 0; k < 24; k += 8) out |= std::min<u32>(255, ((c >> k) & 0xFF) * (256 + kBakedReflection) / 256) << k;
                        c = out;
                    }
                    t.rgba = std::move(px);
                    rim.textures.push_back(std::move(t));
                }
                q.texture = it->second;
                if (q.material.valid)
                    for (float& d : q.material.diffuse) d = std::max(d, 1.0f);
            }
            for (gt3r::scene::Vertex& v : mesh.vertices) {
                if (scale > 0) v.pos[1] *= scale, v.pos[2] *= scale;
                reach = std::max({reach, std::fabs(v.pos[1]), std::fabs(v.pos[2])});
            }
        }
        if (scale > 0) {
            add_tire_wall(rim, std::min(reach, scale));
            try {
                add_wheel_parts(rim, build_body(carf, pat, "disc", false, 0, 1), unit);
            } catch (const std::exception&) { // (no discs)
            }
        }
        const std::string wl = rim_label("g4_", label);
        gt3r::host_make_dir(p.out + "/wheels");
        if (!gt3r::write_host_file(p.out + "/models/" + wl + ".glb", rim_glb(rim))) return {};
        IniDocument w;
        w.set("wheel", "label", wl);
        w.set("wheel", "model", "models/" + wl + ".glb");
        w.set("wheel", "for_sale", "no");
        if (!w.save(p.out + "/wheels/" + wl + ".ini")) return {};
        return wl;
    } catch (const std::exception& e) {
        std::printf("  %s: its own wheels not converted (%s); the donor's are kept\n", label.c_str(), e.what());
        return {};
    }
}

bool port_car(Port& p, const std::string& file) {
    auto fail = [&](const std::string& m) {
        std::printf("  %s: %s\n", file.c_str(), m.c_str());
        ++p.failed;
        return false;
    };
    const std::optional<IniDocument> ini = load_ini(p.src + "/cars/" + file);
    if (!ini) return fail("not read");
    auto get = [&](const char* s, const char* k) { return ini->get(s, k).value_or(""); };
    const std::string label = get("car", "label"), records = get("car", "records"), model_name = get("car", "model_name");
    if (label.empty()) return fail("no [car] label");
    if (records.empty()) return fail("no records file: only exported cars (with `records`) carry their figures");
    const std::optional<Bytes> rb = read_file(p.src + "/cars/" + records);
    if (!rb) return fail("records file " + records + " not read");
    std::string error;
    const std::optional<db::CarRecords> rec = db::CarRecords::parse(*rb, &error);
    if (!rec) return fail("records: " + error);
    const Rows rows{*rec};

    // The car's parts as sold.
    const ByteSpan car_row = rows.row_labeled("GENERIC_CAR", rec->car);
    if (car_row.size() < 0x18) return fail("no car row in the records");
    const ByteSpan set = rows.row("DEFAULT_PARTS", rd32(car_row, 0));
    if (set.size() < 26 * 8) return fail("no parts set in the records");
    auto stock = [&](db::PartTable t) -> ByteSpan {
        for (size_t k = 0; k < 26; ++k)
            if (rd32(set, 8 * k + 4) == u32(t)) return rows.row(db::part_table_name(u32(t)), rd32(set, 8 * k));
        return {};
    };
    const std::optional<db::Chassis> ch = db::Chassis::read(stock(db::PartTable::Chassis));
    const std::optional<db::Engine> en = db::Engine::read(stock(db::PartTable::Engine));
    const std::optional<db::Drivetrain> dt = db::Drivetrain::read(stock(db::PartTable::Drivetrain));
    const std::optional<db::Gear> ge = db::Gear::read(stock(db::PartTable::Gear));
    const ByteSpan en_row = stock(db::PartTable::Engine), rm = stock(db::PartTable::RacingModify);
    // SUSPENSION: the front ride height's default at +0x04, the rear's at +0x0A (u16 mm).
    const ByteSpan su = stock(db::PartTable::Suspension);
    const int ride_front_mm = su.size() >= 0x0C ? su[4] | su[5] << 8 : 0, ride_rear_mm = su.size() >= 0x0C ? su[10] | su[11] << 8 : 0;
    const float ride_front = ride_front_mm * 0.001f, ride_rear = ride_rear_mm * 0.001f;
    if (!ch || !en || !dt) return fail("the records lack the chassis, engine or drivetrain as sold");
    auto tire_size_of = [&](db::PartTable t) -> std::string {
        const ByteSpan tire = stock(t);
        return tire.size() >= 4 ? tire_text(rows.row("TIRESIZE", rd32(tire, 0))) : std::string();
    };
    const std::string front_tire = gt3_tire(tire_size_of(db::PartTable::FrontTire)), rear_tire = gt3_tire(tire_size_of(db::PartTable::RearTire));
    float tire_radius[2] = {};
    for (int axle = 0; axle < 2; ++axle) {
        const ByteSpan tire = stock(axle ? db::PartTable::RearTire : db::PartTable::FrontTire);
        if (tire.size() >= 4)
            if (const auto t = db::TireSize::read(rows.row("TIRESIZE", rd32(tire, 0)))) tire_radius[axle] = t->radius_m();
    }
    const db::Engine::Peak peak = en->peak();

    // The GT3 donor.
    const std::string base = rec->car;
    static const char* kDrive[] = {"FR", "FF", "AWD", "MR", "RR"};
    const int drive = dt->drive <= 4 ? dt->drive : 0;
    const Gt3Car* donor = nullptr;
    for (const Gt3Car& g : *p.gt3)
        if (g.label == base) donor = &g;
    const float kg = float(ch->weight_kg);
    // A formula car borrows from GT3's formula cars only: their tyres, aero and gearing are what such a car needs, and no
    // sports prototype has them. It is mid-engined and lighter than 1 kg a horsepower beyond what any prototype is (the
    // Formula GT: 1.64 PS/kg), or its car model has suspension links (open wheels) and it is light and strong.
    const float ps_per_kg = peak.ps / std::max(1.0f, kg);
    bool formula = drive == 3 && ps_per_kg > 1.3f;
    if (!model_name.empty())
        if (const std::optional<Bytes> cf = gt3r::read_host_file(p.src + "/files/car/lod/" + model_name); cf && cf->size() >= 0x20) {
            const u32 info = rd32(*cf, 0x10);
            if (info && u64(info) + 0x50 <= cf->size()) formula = formula || (rd32(*cf, info + 0x48) > 0 && ps_per_kg > 0.6f);
        }
    if (!donor) {
        float best = 1e9f;
        for (const Gt3Car& g : *p.gt3) {
            if (formula != gt3_formula(g.label)) continue; // (formula cars from formula cars only, and only they from them)
            const float score = std::fabs(std::log(g.ps / std::max(1.0f, peak.ps))) + std::fabs(std::log(g.kg / std::max(1.0f, kg))) + (g.drive == drive ? 0 : 10);
            if (score < best) best = score, donor = &g;
        }
    }
    if (!donor) return fail("no GT3 car to borrow from");
    const bool formula_donor = formula && gt3_formula(donor->label);

    // The maker: GT3's own spelling when GT3 has it, else a maker file.
    std::string maker = get("car", "maker");
    std::string maker_name = maker;
    if (const auto mf = p.maker_files.find(upper(maker)); mf != p.maker_files.end()) maker_name = mf->second.get("maker", "name").value_or(maker);
    else
        maker_name = gt4_maker_name(maker, get("car", "name"));
    if (const auto it = p.gt3_makers.find(upper(maker_name)); it != p.gt3_makers.end()) maker_name = it->second;
    else if (!maker_name.empty()) p.makers_needed[upper(maker_name)] = maker_name;

    // The paints' names (VARIATION<language>: +0x04 the paint's number from 1, +0x0C its name in the language's strings).
    std::vector<std::string> paint_names;
    for (const db::CarRecords::Row& r : rec->rows) {
        if (r.table != "VARIATIONamerican" || r.bytes.size() < 0x10) continue;
        const u32 at = rd32(r.bytes, 0x04);
        if (at < 1 || at > 64) continue;
        if (paint_names.size() < at) paint_names.resize(at);
        if (const std::string* t = rec->text("american_StrDB", rd32(r.bytes, 0x0C))) {
            std::string n = *t;
            for (char& c : n)
                if (c == '=' || c == ';' || c == '[' || c == ']' || c == '\n' || c == '\r' || c == '#') c = '-';
            while (!n.empty() && (n.back() == ' ' || n.back() == '\0')) n.pop_back();
            paint_names[at - 1] = n;
        }
    }
    int liveries = 0;

    // ---- the body ----
    IniDocument out;
    auto set_kv = [&](const char* s, const char* k, const std::string& v) {
        if (!v.empty()) out.set(s, k, v);
    };
    float body_width = 0;
    std::string model_file, night_file, rim;
    gt3r::race::LampDefs lamps;
    bool own_lamps = false;
    if (!model_name.empty()) {
        const std::optional<Bytes> carf = read_file(p.src + "/files/car/lod/" + model_name);
        const Bytes pat = read_file(p.src + "/files/car/lod/" + model_name + ".pat").value_or(Bytes());
        if (carf) {
            try {
                // The body in one of its paints, as GT3 Revisited loads it.
                // `lit`: also the body with its lamps' lenses lit as GT4 draws the car in a night race (the same pictures).
                auto body_in = [&](u32 paint, gt3r::scene::Model* lit = nullptr) {
                    gt3r::scene::Model m = build_body(*carf, pat, model_name, false, 0, -1, paint);
                    add_open_wheel_parts(m, *carf, pat, model_name, *ch, tire_radius, ride_front, ride_rear, paint);
                    // The lamps: the lenses that change with the brake on, then with the lamps on.
                    {
                        gt3r::scene::Model brake = build_body(*carf, pat, model_name, true, 0, -1, paint);
                        tag_lamps(m, brake, true);
                        add_brake_glow(m, brake);
                    }
                    if (lit) {
                        gt3r::scene::Model night = build_body(*carf, pat, model_name, false, 1, -1, paint);
                        add_open_wheel_parts(night, *carf, pat, model_name, *ch, tire_radius, ride_front, ride_rear, paint);
                        // Keep the actual night geometry and pictures (including raised headlamps).
                        const auto brake_night = build_body(*carf, pat, model_name, true, 1, -1, paint);
                        tag_lamps(night, brake_night, true);
                        add_brake_glow(night, brake_night);
                        tag_lamps(night, m, false);
                        *lit = std::move(night);
                    }
                    auto strip_wheel_faces = [&](gt3r::scene::Model& m) {
                        // The wheel faces some bodies draw themselves (flat shapes in the plane of the tires' outer faces, inside the
                        // wheels, which the game textures with the wheel set's picture): GT3 Revisited draws wheels of its own there.
                        for (int axle = 0; axle < 2; ++axle) {
                            const float half = ch->outer_width_mm[axle] * 0.0005f;
                            const float hub_z = (axle == 0 ? -1.0f : 1.0f) * ch->wheelbase_mm * 0.0005f;
                            const float radius = tire_radius[axle], hub_y = radius - (axle == 0 ? ride_front : ride_rear);
                            if (half <= 0 || radius <= 0) continue;
                            // Whole shapes only: a shape with any vertex outside the wheel's disc is bodywork (the arches).
                            for (gt3r::scene::Mesh& mesh : m.meshes) {
                                bool inside = !mesh.indices.empty();
                                for (size_t i = 0; i < mesh.indices.size() && inside; ++i) {
                                    const gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i]];
                                    inside = std::fabs(std::fabs(v.pos[0]) - half) < 0.03f &&
                                             std::hypot(v.pos[1] - hub_y, v.pos[2] - hub_z) < 1.1f * radius;
                                }
                                if (inside) {
                                    mesh.indices.clear();
                                    continue;
                                }
                                // A single shape of a mesh too (a panel the game cuts with its picture's holes, a strip of it left
                                // across the opening's lower half): flat in that plane, inside the wheel's outline from front to back
                                // and below the tire's top. Arch bodywork in that plane reaches over the tire.
                                std::erase_if(mesh.primitives, [&](const gt3r::scene::Primitive& prim) {
                                    if (prim.index_count < 3 || size_t(prim.first_index) + prim.index_count > mesh.indices.size()) return false;
                                    for (u32 i = prim.first_index; i < prim.first_index + prim.index_count; ++i) {
                                        const gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i]];
                                        if (std::fabs(std::fabs(v.pos[0]) - half) >= 0.03f || std::fabs(v.pos[2] - hub_z) >= 1.25f * radius ||
                                            v.pos[1] >= hub_y + 0.9f * radius)
                                            return false;
                                    }
                                    return true;
                                });
                                // And single triangles of a shape that is bodywork too (a cut-out panel sharing its shape with the
                                // sills): flat in that plane, inside the wheel's outline from front to back and below the hub, where
                                // only the tire is. Made empty (all three corners one point) so the shapes' ranges stay as they are.
                                for (const gt3r::scene::Primitive& prim : mesh.primitives)
                                    for (u32 i = prim.first_index; i + 2 < prim.first_index + prim.index_count && i + 2 < mesh.indices.size(); i += 3) {
                                        bool wheel = true;
                                        for (u32 k = 0; k < 3 && wheel; ++k) {
                                            const gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i + k]];
                                            wheel = std::fabs(std::fabs(v.pos[0]) - half) < 0.03f && std::fabs(v.pos[2] - hub_z) < 1.25f * radius &&
                                                    v.pos[1] < hub_y + 0.1f * radius;
                                        }
                                        if (wheel) mesh.indices[i + 1] = mesh.indices[i + 2] = mesh.indices[i];
                                    }
                                // The arches' cut-out panels in that plane, whose lower edge (at the hub's height) reads past their
                                // clamped picture's last row: GT4 draws that row's empty part there, while GT3 Revisited's smaller
                                // mip levels spread the row's painted part along the edge, a line across the wheel. Their corners
                                // are held one and a half texels inside the picture (corners outside it that no other shape shares).
                                {
                                    std::vector<int> owner(mesh.vertices.size(), -1); // the primitive using a vertex; -2 for several
                                    for (size_t q = 0; q < mesh.primitives.size(); ++q)
                                        for (u32 i = mesh.primitives[q].first_index; i < mesh.primitives[q].first_index + mesh.primitives[q].index_count && i < mesh.indices.size(); ++i) {
                                            int& o = owner[mesh.indices[i]];
                                            o = o == -1 || o == int(q) ? int(q) : -2;
                                        }
                                    for (size_t q = 0; q < mesh.primitives.size(); ++q) {
                                        const gt3r::scene::Primitive& prim = mesh.primitives[q];
                                        if (!(prim.flags & gt3r::scene::kAlphaTest) || prim.texture < 0 || size_t(prim.texture) >= m.textures.size()) continue;
                                        const gt3r::scene::Texture& tx = m.textures[size_t(prim.texture)];
                                        if (!tx.clamp_u && !tx.clamp_v) continue;
                                        for (u32 i = prim.first_index; i < prim.first_index + prim.index_count && i < mesh.indices.size(); ++i) {
                                            gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i]];
                                            if (owner[mesh.indices[i]] != int(q) || std::fabs(std::fabs(v.pos[0]) - half) >= 0.03f ||
                                                std::fabs(v.pos[2] - hub_z) >= 1.25f * radius || v.pos[1] >= hub_y + 0.25f * radius)
                                                continue;
                                            const float mu = 1.5f / float(std::max<u32>(tx.width, 1)), mv = 1.5f / float(std::max<u32>(tx.height, 1));
                                            if (tx.clamp_u && (v.uv[0] < 0 || v.uv[0] > 1)) v.uv[0] = std::clamp(v.uv[0], mu, 1 - mu);
                                            if (tx.clamp_v && (v.uv[1] < 0 || v.uv[1] > 1)) v.uv[1] = std::clamp(v.uv[1], mv, 1 - mv);
                                        }
                                    }
                                }
                            }
                        }
                        // The body's frame has y = 0 at the ride height (the body's underside above the road, the front at -z); a glTF
                        // body has its origin on the ground: lifted by the stock ride heights, front axle to rear axle.
                        const float half_wb = ch->wheelbase_mm * 0.0005f;
                        for (gt3r::scene::Mesh& mesh : m.meshes)
                            for (gt3r::scene::Vertex& v : mesh.vertices) {
                                const float t = half_wb > 0 ? (v.pos[2] + half_wb) / (2 * half_wb) : 0.5f; // 0 front axle, 1 rear
                                v.pos[1] += ride_front + (ride_rear - ride_front) * t;
                            }
                        float lo = 1e9f, hi = -1e9f;
                        for (const gt3r::scene::Mesh& mesh : m.meshes)
                            if (mesh.lod == 0)
                                for (const gt3r::scene::Vertex& v : mesh.vertices) {
                                    const auto& t = mesh.transform;
                                    const float x = t[0] * v.pos[0] + t[4] * v.pos[1] + t[8] * v.pos[2] + t[12];
                                    lo = std::min(lo, x), hi = std::max(hi, x);
                                }
                        if (hi > lo) body_width = (hi - lo) * 1000.0f;
                        mark_reflective(m);
                        bake_reflection(m);
                        // Vertex colours are the PS2's, 0x80 = 1.0 (docs/formats/model.md); a glTF's 255 = 1.0.
                        for (gt3r::scene::Mesh& mesh : m.meshes)
                            for (gt3r::scene::Vertex& v : mesh.vertices) {
                                u32 c = v.color & 0xFF000000u;
                                for (int k = 0; k < 3; ++k) c |= std::min<u32>(255, ((v.color >> (8 * k)) & 0xFF) * 2) << (8 * k);
                                v.color = c;
                            }
                    };
                    strip_wheel_faces(m);
                    if (lit) strip_wheel_faces(*lit);
                    return m;
                };
                gt3r::scene::Model lit_body;
                gt3r::scene::Model m = body_in(0, &lit_body);
                // GT3 Revisited swaps a livery's picture in by the key of the picture it replaces, so two pictures alike in
                // the first paint would take one picture in every other paint, though a paint may colour them apart (a body
                // panel and a trim of the same colour). Each gets a key of its own: one texel's lowest blue bit, unseen.
                auto unique_keys = [](gt3r::scene::Model& model) {
                    std::set<u64> keys;
                    for (gt3r::scene::Texture& t : model.textures) {
                        const size_t n = size_t(t.width) * t.height;
                        if (!n || t.rgba.size() < n) continue;
                        u64 key = gt3r::texture_pack::key_of(t.width, t.height, t.rgba.data());
                        for (size_t i = 0; !keys.insert(key).second && i < n; ++i) {
                            t.rgba[i] ^= 0x00010000u;
                            key = gt3r::texture_pack::key_of(t.width, t.height, t.rgba.data());
                        }
                    }
                };
                unique_keys(m);
                const float half_wb = ch->wheelbase_mm * 0.0005f;
                // Use the shared lossless lamp format, in exactly the body's lifted frame.
                lamps = race::read_car_lamps(*carf, car::CarFile::parse(*carf).info);
                const auto lift = [&](float z) {
                    const float t = half_wb > 0 ? (z + half_wb) / (2 * half_wb) : 0.5f;
                    return ride_front + (ride_rear - ride_front) * t;
                };
                for (auto& list : lamps)
                    for (auto& d : list) {
                        d.rec.pos.y += lift(d.rec.pos.z);
                        d.rec.test.y += lift(d.rec.test.z);
                    }
                own_lamps = true; // empty lists deliberately clear a donor's lights too
                const Bytes glb = compact_glb(m);
                model_file = "models/" + label + ".glb";
                if (!gt3r::write_host_file(p.out + "/" + model_file, glb)) return fail("could not write " + model_file);
                // Evening and night: the lamps lit, the tail lamps too (GT3 Revisited draws a body of a mod's own the same
                // braking or not, so the brake lamps' lenses glow all the time then, as tail lamps).
                unique_keys(lit_body);
                light_tails(lit_body, lamps);
                if (const Bytes lit = compact_glb(lit_body); !lit.empty()) {
                    night_file = "models/" + label + "_night.glb";
                    if (!gt3r::write_host_file(p.out + "/" + night_file, lit)) night_file.clear();
                }
                // GT4's other paints (its colours, or a race car's liveries): GT3 Revisited recolours a glTF body with a tint
                // only, so each is a livery of the car (docs/MODDING.md "Liveries", "On mod cars"): the body's pictures
                // that differ in that paint, each named after the paint-0 picture it replaces (the key of its embedded image).
                const u32 paints = std::min<u32>(body_paints(*carf, pat), 32);
                for (u32 k = 1; k < paints; ++k) {
                    try {
                        const gt3r::scene::Model mk = body_in(k);
                        // The body's pictures, paint by paint alike; the brake lamps' glow (which no paint changes) is left out.
                        auto painted = [](const gt3r::scene::Model& model) {
                            std::vector<size_t> own;
                            for (size_t j = 0; j < model.textures.size(); ++j)
                                if (model.textures[j].name.rfind(kBrakeGlowTexture, 0) != 0) own.push_back(j);
                            return own;
                        };
                        const std::vector<size_t> base_own = painted(m), paint_own = painted(mk);
                        if (base_own.size() != paint_own.size()) continue;
                        const std::string dir = "liveries/" + label + "_" + std::to_string(k);
                        int written = 0;
                        std::set<std::string> done;
                        for (size_t at = 0; at < base_own.size(); ++at) {
                            const size_t j = base_own[at];
                            const gt3r::scene::Texture& a = m.textures[j];
                            const gt3r::scene::Texture& b = mk.textures[paint_own[at]];
                            const size_t n = size_t(a.width) * a.height;
                            if (!n || a.width != b.width || a.height != b.height || a.rgba.size() < n || b.rgba.size() < n ||
                                std::equal(a.rgba.begin(), a.rgba.begin() + std::ptrdiff_t(n), b.rgba.begin()))
                                continue;
                            const std::string file = "body-" + std::to_string(j) + "-" +
                                                     gt3r::texture_pack::key_name(gt3r::texture_pack::key_of(a.width, a.height, a.rgba.data())) + ".png";
                            if (!done.insert(file).second) continue;
                            if (!written) gt3r::host_make_dir(p.out + "/liveries"), gt3r::host_make_dir(p.out + "/" + dir);
                            // A livery's alpha is how much of the car it covers; GT4's is the paint's shine, through which the first
                            // colour showed along the panels' edges. The cut-outs stay the car's own picture's.
                            std::vector<u32> px(b.rgba.begin(), b.rgba.begin() + std::ptrdiff_t(n));
                            for (u32& c : px) c |= 0xFF000000u;
                            if (gt3r::write_host_file(p.out + "/" + dir + "/" + file, gt3r::encode_png(b.width, b.height, px))) ++written;
                        }
                        if (!written) continue;
                        IniDocument li;
                        li.set("livery", "name", k < paint_names.size() && !paint_names[k].empty() ? paint_names[k] : "Paint " + std::to_string(k + 1));
                        li.set("livery", "author", "Polyphony Digital (converted by GT Mod Manager)");
                        li.set("livery", "model", "mod:" + label);
                        li.set("livery", "paint", "0");
                        li.save(p.out + "/" + dir + "/livery.ini");
                        ++liveries;
                    } catch (const std::exception& e) {
                        std::printf("  %s: paint %u not converted (%s)\n", label.c_str(), k + 1, e.what());
                    }
                }
                // GT4's rim radius over GT3 Revisited's unit, both axles' mean (a car wears one rim model).
                float scale = 0, unit = 0;
                for (int axle = 0; axle < 2; ++axle) {
                    int w = 0, a = 0, d = 0;
                    const ByteSpan tire = stock(axle ? db::PartTable::RearTire : db::PartTable::FrontTire);
                    const auto t = tire.size() >= 4 ? db::TireSize::read(rows.row("TIRESIZE", rd32(tire, 0))) : std::nullopt;
                    if (!t || t->rim_inches <= 0 || std::sscanf((axle ? rear_tire : front_tire).c_str(), "%d/%dR%d", &w, &a, &d) != 3 || d <= 0) {
                        scale = unit = 0;
                        break;
                    }
                    const float u = d * 0.0127f + 0.25f * float(w * a) * 1e-5f;
                    unit += u / 2, scale += t->rim_inches * 0.0127f / u / 2;
                }
                rim = port_rim(p, *carf, pat, label, scale, unit);
            } catch (const std::exception& e) {
                std::printf("  %s: body not converted (%s); the donor's body is used\n", label.c_str(), e.what());
            }
        }
    }

    // ---- the car file ----
    out.set("car", "label", label);
    set_kv("car", "name", get("car", "name"));
    set_kv("car", "maker", maker_name);
    set_kv("car", "year", get("car", "year"));
    out.set("car", "price", price_for(p, label, get("car", "price"), get("car", "maker"), std::atoi(get("car", "year").c_str())));
    out.set("car", "category", get("car", "category") == "racing" ? "race" : "production");
    out.set("car", "donor", donor->label);
    if (!model_file.empty()) out.set("car", "fit_body", "no");
    if (own_lamps) write_lamps(out, lamps);

    out.set("body", "weight_kg", std::to_string(ch->weight_kg));
    if (ch->front_weight_pct) out.set("body", "front_weight_pct", std::to_string(ch->front_weight_pct));
    if (ch->length_mm) out.set("body", "length_mm", std::to_string(ch->length_mm));
    if (body_width > 500) out.set("body", "width_mm", fmt(body_width));
    if (ch->height_mm) out.set("body", "height_mm", std::to_string(ch->height_mm));
    if (ch->wheelbase_mm) out.set("body", "wheelbase_mm", std::to_string(ch->wheelbase_mm));
    if (ride_front_mm > 0 && ride_front_mm < 400) out.set("body", "ride_height_mm", std::to_string(ride_front_mm));
    if (rm.size() >= 0x15) { // RACINGMODIFY: the treads less twice the wheels' offsets, the drag coefficient x 100
        for (int axle = 0; axle < 2; ++axle) {
            const int tread = rm[2 + 2 * axle] | rm[3 + 2 * axle] << 8, offset = gt3r::s8(rm[0x13 + axle]);
            if (tread > 0) out.set("body", axle ? "rear_track_mm" : "front_track_mm", std::to_string(tread - 2 * offset));
        }
        if (rm[0x0C]) out.set("body", "cd", fmt(rm[0x0C] / 100.0, 2));
    }
    // The frontal area from the car's own size (about 0.82 x width x height, as iniEdit estimates it); else the donor's
    // area would set the drag of a car of another size.
    {
        const float w = body_width > 500 ? body_width : 0, h = ch->height_mm;
        if (w > 0 && h > 0) out.set("body", "frontal_area_m2", fmt(0.82 * w * 0.001 * h * 0.001, 2));
    }

    out.set("powertrain", "type", "engine");
    if (en->points > 1) {
        // GT3 Revisited takes up to 16 points: every point, else 16 spread over the curve with its ends.
        std::vector<int> pick;
        const int n = en->points;
        for (int i = 0; i < std::min(n, 16); ++i) pick.push_back(n <= 16 ? i : int(std::lround(i * (n - 1) / 15.0)));
        std::string curve;
        for (int i : pick) {
            if (!curve.empty()) curve += ' ';
            curve += std::to_string(en->rpm[size_t(i)] * 100) + ":" + fmt(en->torque[size_t(i)] * 0.01 * 9.80665);
        }
        out.set("powertrain", "curve", curve);
    }
    if (en->rev_limit) out.set("powertrain", "max_rpm", std::to_string(en->rev_limit * 100));
    if (en->idle_rpm10) out.set("powertrain", "idle_rpm", std::to_string(en->idle_rpm10 * 10));
    if (en->output_pct) out.set("powertrain", "output_pct", std::to_string(en->output_pct));
    auto text = [&](size_t off) -> std::string {
        const std::string* t = rec->text("UnistrDB", rd32(en_row, off));
        return t ? *t : std::string();
    };
    set_kv("powertrain", "displacement", text(0x00));
    set_kv("powertrain", "layout", text(0x04));
    set_kv("powertrain", "aspiration", text(0x0C));
    // The engine sound: the same car's on the GT3 disc (the donor's), else the GT3 engine most like this one (its layout
    // and cylinders, its aspiration, then the nearest displacement), so a V8 does not sound like a four.
    std::string sound_from;
    if (donor->label != base && !formula_donor) { // (a formula donor's engine is a formula engine: its sound is kept)
        const std::string kind = engine_kind(text(0x04));
        const bool boosted = turbo(text(0x0C));
        const float cc = cc_of(text(0x00));
        const Gt3Car* best = nullptr;
        float best_score = 1e9f;
        for (const Gt3Car& g : *p.gt3) {
            if (g.sound < 0) continue;
            float score = (engine_kind(g.layout) == kind ? 0.0f : 4.0f) + (turbo(g.aspiration) == boosted ? 0.0f : 2.0f);
            score += cc > 0 && g.cc > 0 ? std::fabs(std::log(g.cc / cc)) * 3 : 1.0f;
            score += std::fabs(std::log(std::max(1.0f, g.ps) / std::max(1.0f, peak.ps))) * 0.5f;
            if (score < best_score) best_score = score, best = &g;
        }
        if (best && best != donor && !kind.empty()) {
            out.set("powertrain", "sound_id", std::to_string(best->sound));
            sound_from = best->label;
        }
    }

    out.set("drivetrain", "drive", kDrive[drive]);
    if (drive == 2 && dt->front_torque_pct && dt->front_torque_pct < 100) out.set("drivetrain", "front_torque_pct", std::to_string(dt->front_torque_pct));
    bool gears_kept = false;
    // (A gearbox can list fewer gears than its count: the rest are 0.)
    int forward = 0;
    while (ge && forward < ge->gears && forward < 7 && ge->ratio[size_t(forward)] > 0) ++forward;
    if (ge && !ge->computed && forward > 0 && ge->gears <= 7) {
        std::string g;
        for (int i = 0; i < forward; ++i) g += (i ? " " : "") + fmt(ge->ratio[size_t(i)] / 1000.0, 3);
        out.set("drivetrain", "gears", g);
        if (ge->final_drive) out.set("drivetrain", "final_drive", fmt(ge->final_drive / 1000.0, 3));
        if (ge->reverse) out.set("drivetrain", "reverse", fmt(gt3_reverse_ratio(ge->reverse / 1000.0), 3));
    } else if (const auto cg = p.computed_gears.find(base); ge && ge->computed && cg != p.computed_gears.end()) {
        std::string g;
        for (size_t i = 0; i < cg->second.forward.size(); ++i) g += (i ? " " : "") + fmt(cg->second.forward[i], 3);
        out.set("drivetrain", "gears", g);
        if (cg->second.final_drive > 0) out.set("drivetrain", "final_drive", fmt(cg->second.final_drive, 3));
        if (cg->second.reverse > 0) out.set("drivetrain", "reverse", fmt(gt3_reverse_ratio(cg->second.reverse), 3));
    } else {
        gears_kept = true;
    }

    set_kv("tires", "front", front_tire);
    set_kv("tires", "rear", rear_tire);

    if (!model_file.empty()) out.set("model", "file", model_file);
    if (!night_file.empty()) out.set("model", "eve", night_file), out.set("model", "night", night_file);
    if (!rim.empty()) out.set("model", "wheel", rim); // its own rim (wheels/<rim>.ini)
    // The body's paint textures already carry the GT4 paint (paint 0 is baked in); GT3 Revisited multiplies its paint
    // materials by the chosen colour, so the car's only colour is white, else the donor's colours tint them (white
    // cars came out grey).
    if (!model_file.empty()) out.set("paints", !paint_names.empty() && !paint_names[0].empty() ? paint_names[0] : "Original", "#FFFFFF");

    // ---- pictures ----
    out.set("dealer", "for_sale", p.disc_cars || get("dealer", "for_sale").empty() ? "yes" : get("dealer", "for_sale"));
    const std::string pic = p.src + "/files/piece/";
    if (const auto img = read_tex1(pic + "car_pict/" + label + ".img"))
        if (write_png(p.out + "/images/" + label + ".png", fit(*img, 640, 448, 0xFF000000u))) out.set("dealer", "picture", "images/" + label + ".png");
    if (const auto img = read_tex1(pic + "car_mini/" + label + ".img"))
        if (write_png(p.out + "/images/" + label + "_thumb.png", fit(*img, 51, 27, 0xFF000000u))) out.set("dealer", "thumb", "images/" + label + "_thumb.png");
    for (const char* dir : {"car_logo2/", "car_logo/"})
        if (const auto img = read_tex1(pic + dir + label + ".img")) {
            if (write_png(p.out + "/images/" + label + "_logo.png", fit(*img, 256, 80, 0))) out.set("dealer", "logo", "images/" + label + "_logo.png");
            break;
        }

    std::string header = "; " + get("car", "name") + ", converted from a Gran Turismo 4 Revisited car mod by GT Mod Manager (gtcarport).\n"
                         "; GT3's " + donor->label + " lends what the file leaves out (suspension geometry, brakes, compounds, engine sound).\n";
    if (!sound_from.empty()) header += "; Its engine sound is GT3's " + sound_from + "'s, the most alike engine.\n";
    const std::string body = header + out.serialize();
    if (!gt3r::write_host_file(p.out + "/cars/" + label + ".ini", ByteSpan(reinterpret_cast<const u8*>(body.data()), body.size())))
        return fail("could not write the car file");
    std::printf("  %-40s donor %-24s %4.0f PS %5d kg %s%s%s%s\n", label.c_str(), donor->label.c_str(), double(peak.ps), ch->weight_kg, kDrive[drive],
                model_file.empty() ? "  (donor's body)" : "", gears_kept ? "  (computed gearbox: the donor's ratios)" : "",
                liveries ? ("  " + std::to_string(liveries + 1) + " paints").c_str() : "");
    ++p.ported;
    return true;
}

int run(const std::string& gt3_disc, std::string src, std::string out, bool disc_cars = false,
        std::map<std::string, Port::Gears> computed_gears = {}, std::function<std::optional<Bytes>(const std::string&)> gt4_read = {}) {
    while (src.size() > 1 && (src.back() == '/' || src.back() == '\\')) src.pop_back();
    while (out.size() > 1 && (out.back() == '/' || out.back() == '\\')) out.pop_back();
    const std::optional<IniDocument> mod = load_ini(src + "/mod.ini");
    if (!mod) {
        std::fprintf(stderr, "error: %s/mod.ini not read (give a mod's folder: the one with mod.ini and cars/)\n", src.c_str());
        return 1;
    }
    const std::unique_ptr<gt3r::Disc> disc = gt3r::Disc::open(gt3_disc);
    gt3r::data::CarDatabase db;
    if (!db.load(disc->volume())) {
        std::fprintf(stderr, "error: the GT3 disc's car database: %s\n", db.player_error().c_str());
        return 1;
    }
    const std::vector<Gt3Car> cars = gt3_cars(db);
    Port p;
    p.src = src, p.out = out, p.gt3 = &cars, p.vol = &disc->volume(), p.disc_cars = disc_cars, p.computed_gears = std::move(computed_gears), p.gt4_read = std::move(gt4_read);
    // The disc's makers, every car's (race cars that lend nothing included), by their names as a car file spells them:
    // GT3 Revisited matches a car's maker by name, case aside ("Citroën" finds the disc's).
    gt3r::text::JisTable jis;
    if (const gt3r::Volume::Entry* e = disc->volume().find("font/jis2uni.dat"))
        try {
            if (const Bytes j = disc->volume().read(*e); gt3r::text::JisTable::is_utbl(j)) jis = gt3r::text::JisTable::parse(j);
        } catch (const std::exception&) {
        }
    for (const gt3r::data::Car& c : db.cars())
        if (const std::string m = gt3r::text::game_text_to_utf8(c.maker, jis.empty() ? nullptr : &jis); !m.empty())
            p.gt3_makers.try_emplace(upper(m), m);
    for (const std::string& f : files_in(src + "/makers"))
        if (f.size() > 4 && f.compare(f.size() - 4, 4, ".ini") == 0)
            if (std::optional<IniDocument> m = load_ini(src + "/makers/" + f)) {
                const std::string key = f.substr(0, f.size() - 4);
                p.maker_files[upper(m->get("maker", "name").value_or(key))] = *m;
                p.maker_files[upper(key)] = *m;
            }
    for (const char* d : {"", "/cars", "/models", "/images", "/makers"}) gt3r::host_make_dir(out + d);

    IniDocument m;
    m.set("mod", "name", mod->get("mod", "name").value_or("Cars") + " (GT3)");
    m.set("mod", "version", mod->get("mod", "version").value_or("1.0"));
    m.set("mod", "author", mod->get("mod", "author").value_or(""));
    m.set("mod", "description", mod->get("mod", "description").value_or("") + " Converted from the Gran Turismo 4 Revisited mod.");
    m.save(out + "/mod.ini");

    std::vector<std::string> files;
    for (const std::string& f : files_in(src + "/cars"))
        if (f.size() > 4 && f.compare(f.size() - 4, 4, ".ini") == 0) files.push_back(f);
    std::sort(files.begin(), files.end());
    for (const std::string& f : files)
        if (const std::optional<IniDocument> c = load_ini(src + "/cars/" + f))
            if (const int price = std::atoi(c->get("car", "price").value_or("").c_str()); price > 0)
                p.priced.push_back({c->get("car", "maker").value_or(""), std::atoi(c->get("car", "year").value_or("").c_str()), price});
    std::printf("%s: %zu car files\n", mod->get("mod", "name").value_or("the mod").c_str(), files.size());
    for (const std::string& f : files) port_car(p, f);

    // Makers GT3 lacks.
    for (const auto& [up, name] : p.makers_needed) {
        std::string key;
        for (char c : name) key += std::isalnum(u8(c)) ? char(std::tolower(u8(c))) : '_';
        IniDocument mk;
        mk.set("maker", "name", name);
        const auto mf = p.maker_files.find(up);
        const std::string country = mf != p.maker_files.end() ? mf->second.get("maker", "country").value_or("") : "";
        mk.set("maker", "region", country.empty() ? region_of_maker(name) : region_of_country(country));
        if (mf != p.maker_files.end()) {
            if (auto d = mf->second.get("maker", "description")) mk.set("maker", "description", *d);
            if (auto icon = mf->second.get("maker", "icon"))
                if (auto img = read_png(src + "/" + *icon); img && write_png(out + "/images/" + key + "_icon.png", fit(*img, 51, 27, 0xFF000000u)))
                    mk.set("maker", "icon", "images/" + key + "_icon.png");
            if (auto logo = mf->second.get("maker", "logo"))
                if (auto img = read_png(src + "/" + *logo); img && write_png(out + "/images/" + key + "_logo.png", fit(*img, 475, 190, 0)))
                    mk.set("maker", "logo", "images/" + key + "_logo.png");
        }
        // Without a mod's pictures, the GT4 disc's: the region page's button (piece/tuner_logo2/<key>.img) and the dealer's
        // logo (piece/tuner_logo/<key>.img), by GT4's key for the maker (its name in lower case letters and digits:
        // "alfaromeo"; else its first word: "polyphony"). Without a button the dealer shows a blank one.
        if (p.gt4_read && (!mk.get("maker", "icon") || !mk.get("maker", "logo"))) {
            std::string whole, first;
            bool in_first = true;
            for (char c : name) {
                if (std::isalnum(u8(c))) {
                    whole += char(std::tolower(u8(c)));
                    if (in_first) first += char(std::tolower(u8(c)));
                } else if (!first.empty()) {
                    in_first = false;
                }
            }
            for (const std::string& k : {whole, first}) {
                if (k.empty()) continue;
                const std::optional<Picture> button = tex1_picture(p.gt4_read("piece/tuner_logo2/" + k + ".img"));
                const std::optional<Picture> logo = tex1_picture(p.gt4_read("piece/tuner_logo/" + k + ".img"));
                if (!button && !logo) continue;
                gt3r::host_make_dir(out + "/images");
                if (!mk.get("maker", "icon") && button && write_png(out + "/images/" + key + "_icon.png", fit(*button, 51, 27, 0xFF000000u)))
                    mk.set("maker", "icon", "images/" + key + "_icon.png");
                if (!mk.get("maker", "logo") && logo && write_png(out + "/images/" + key + "_logo.png", fit(*logo, 475, 190, 0)))
                    mk.set("maker", "logo", "images/" + key + "_logo.png");
                break;
            }
            if (!mk.get("maker", "icon")) std::printf("  maker %s: no button picture on the GT4 disc\n", name.c_str());
        }
        mk.save(out + "/makers/" + key + ".ini");
        std::printf("  maker %s: a dealer of its own (region %s)\n", name.c_str(), mk.get("maker", "region")->c_str());
    }
    std::printf("%d cars converted, %d not\n", p.ported, p.failed);
    return p.failed && !p.ported ? 1 : 0;
}

} // namespace

// The GT4 program's makers, tuners and countries by number, as GT4 Revisited names them (a car's maker, exported), the
// makers in capitals as GT3's are.
void name_makers(gt4r::Disc& disc, db::SpecDb& sdb) {
    try {
        const std::shared_ptr<const gt3r::CoreImage> image = disc.program_image();
        if (!image) return;
        menu::ProgramTables names = menu::ProgramTables::find(image->program, image->load_address);
        for (auto& [id, name] : names.makers) name = upper(name); // (as GT3 spells its makers: "NISSAN")
        sdb.set_names(names.makers, names.tuners, names.countries);
    } catch (const std::exception&) {
        // (no names: the cars' makers stay unnamed)
    }
}

// GT4 disc cars for GT3 Revisited: each exported as GT4 Revisited exports a car (its rows, models and pictures, db/car_export.h)
// into a scratch mod beside `out`, then converted from there as a car mod is.
int gt4_to_gt3(const std::string& gt4_disc, const std::string& gt3_disc, const std::string& out, const std::vector<std::string>& labels) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(gt4_disc);
    gt3r::Volume* vol = &disc->volume();
    auto read = [vol](const std::string& path) -> std::optional<Bytes> {
        const gt3r::Volume::Entry* e = vol->find(path);
        return e ? std::optional<Bytes>(vol->read(*e)) : std::nullopt;
    };
    db::SpecDb sdb(read, [vol](const std::string& dir) { return vol->list_dir(dir); }, "american");
    name_makers(*disc, sdb);
    std::string src = out;
    while (src.size() > 1 && (src.back() == '/' || src.back() == '\\')) src.pop_back();
    src += ".gt4-export";
    std::error_code ec;
    std::filesystem::remove_all(std::filesystem::u8path(src), ec);
    const std::string source = !disc->info().description.empty() ? disc->info().description : disc->info().serial;
    std::vector<std::string> chosen;
    if (labels.size() == 1 && labels[0] == "all")
        for (const db::CarEntry& c : sdb.cars()) chosen.push_back(c.label);
    else
        chosen = labels;
    int missing = 0;
    for (const std::string& l : chosen) {
        std::string why;
        if (!db::export_car(sdb, read, l, src, disc->info().key, source, &why)) {
            std::printf("  %s: not exported from the GT4 disc (%s)\n", l.c_str(), why.c_str());
            ++missing;
        }
    }
    int code = 1;
    if (gt3r::host_path_exists(src + "/mod.ini")) {
        // A computed gearbox's ratios, as GT4 makes them for the car as sold (GT4 Revisited's 0x443240).
        std::map<std::string, Port::Gears> gears;
        const sim::Program program = sim::Program::load(*disc);
        for (const std::string& l : chosen) {
            sim::Equipment e;
            if (!sim::stock_car(sdb, program, l, e)) continue;
            const std::optional<db::Gear> g = db::Gear::read(db::part_row(sdb, e.part(sim::Equipment::Gear)));
            if (!g || !g->computed) continue;
            Port::Gears pg;
            for (int i = 1; i <= g->gears && i <= 7; ++i)
                if (const u16 r = e.h(sim::Equipment::GearRatios + 2 * u32(i)); r) pg.forward.push_back(r / 1000.0);
            pg.reverse = std::abs(int16_t(e.h(sim::Equipment::GearRatios))) / 1000.0;
            pg.final_drive = e.h(sim::Equipment::FinalDrive) / 1000.0;
            if (int(pg.forward.size()) == g->gears) gears[l] = std::move(pg);
        }
        code = run(gt3_disc, src, out, true, std::move(gears), read);
        IniDocument m;
        m.set("mod", "name", "Gran Turismo 4 cars");
        m.set("mod", "version", "1");
        m.set("mod", "author", "converted by GT Mod Manager");
        m.set("mod", "description", "Cars of your Gran Turismo 4 disc (" + source + "), converted by GT Mod Manager. They hold that disc's data: for your own use.");
        m.save(out + "/mod.ini");
    } else {
        std::printf("0 cars converted, %d not\n", missing);
    }
    std::filesystem::remove_all(std::filesystem::u8path(src), ec);
    if (missing) std::printf("%d cars could not be exported from the GT4 disc\n", missing);
    return code;
}

int list_gt4_cars(const std::string& gt4_disc) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(gt4_disc);
    gt3r::Volume* vol = &disc->volume();
    db::SpecDb sdb(
        [vol](const std::string& path) -> std::optional<Bytes> {
            const gt3r::Volume::Entry* e = vol->find(path);
            return e ? std::optional<Bytes>(vol->read(*e)) : std::nullopt;
        },
        [vol](const std::string& dir) { return vol->list_dir(dir); }, "american");
    std::printf("#disc\t%s\t%s\n", disc->info().serial.c_str(), disc->info().description.c_str());
    for (const db::CarEntry& c : sdb.cars()) {
        std::string name = c.name;
        for (char& ch : name)
            if (ch == '\t' || ch == '\n' || ch == '\r') ch = ' ';
        std::printf("%s\t%s\t\t\n", c.label.c_str(), name.c_str()); // (a GT4 name starts with its maker)
    }
    return 0;
}

// The figures of every car of a GT4 disc (gt3_specs in carport.h says the lines).
int gt4_specs(const std::string& gt4_disc) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(gt4_disc);
    gt3r::Volume* vol = &disc->volume();
    db::SpecDb sdb(
        [vol](const std::string& path) -> std::optional<Bytes> {
            const gt3r::Volume::Entry* e = vol->find(path);
            return e ? std::optional<Bytes>(vol->read(*e)) : std::nullopt;
        },
        [vol](const std::string& dir) { return vol->list_dir(dir); }, "american");
    const sim::Program program = sim::Program::load(*disc);
    const db::Strings* texts = sdb.strings("UnistrDB");
    std::printf("#disc\t%s\t%s\n", disc->info().serial.c_str(), disc->info().description.c_str());
    for (const db::CarEntry& c : sdb.cars()) {
        const std::optional<db::CarParts> parts = db::car_parts(sdb, c.label);
        if (!parts) continue;
        auto row = [&](db::PartTable t) { return db::part_row(sdb, parts->part(t)); };
        const ByteSpan engine = row(db::PartTable::Engine);
        const auto ch = db::Chassis::read(row(db::PartTable::Chassis));
        const auto en = db::Engine::read(engine);
        const auto dt = db::Drivetrain::read(row(db::PartTable::Drivetrain));
        const auto ge = db::Gear::read(row(db::PartTable::Gear));
        if (!ch || !en || !dt || en->points < 2) continue;
        auto clean = [](std::string s) {
            for (char& k : s)
                if (u8(k) < 32 || k == ';' || k == '#') k = ' ';
            while (!s.empty() && s.back() == ' ') s.pop_back();
            return s;
        };
        std::string line = c.label + "\t" + clean(c.name) + "\t\t"; // (a GT4 name starts with its maker)
        if (parts->car_row.size() >= 0x0E) line += std::to_string(parts->car_row[0x0C] | parts->car_row[0x0D] << 8);
        auto put = [&](const char* key, const std::string& v) {
            if (!v.empty()) line += "\t" + std::string(key) + "=" + v;
        };
        auto num = [&](const char* key, double v, int decimals = 0) {
            if (v > 0) put(key, fmt(v, decimals));
        };
        if (parts->car_row.size() >= 0x12) {
            static const char* kCategory[] = {"normal", "racing", "tuning", "concept"};
            if (const u32 k = parts->car_row[0x11] % 100u; k < 4) put("car.category", kCategory[k]);
            num("car.price", rd32(parts->car_row, 0x08));
        }
        num("body.weight_kg", ch->weight_kg);
        num("body.front_weight_pct", ch->front_weight_pct);
        num("body.length_mm", ch->length_mm);
        num("body.height_mm", ch->height_mm);
        num("body.wheelbase_mm", ch->wheelbase_mm);
        std::string curve;
        for (int i = 0; i < en->points && i < 24; ++i)
            curve += (i ? " " : "") + std::to_string(en->rpm[size_t(i)] * 100) + ":" + fmt(en->torque[size_t(i)] * 0.0980665, 1);
        put("powertrain.type", "engine");
        put("powertrain.curve", curve);
        num("powertrain.rated_kw", en->catalog_ps * 0.73549875, 2);
        num("powertrain.torque_nm", en->catalog_torque * 0.0980665, 1);
        num("powertrain.max_rpm", en->rev_limit * 100);
        num("powertrain.idle_rpm", en->idle_rpm10 * 10);
        num("powertrain.output_pct", en->output_pct);
        if (texts && engine.size() >= 0x1A) {
            put("powertrain.displacement", clean(texts->at(rd32(engine, 0x00))));
            put("powertrain.layout", clean(texts->at(rd32(engine, 0x04))));
            put("powertrain.aspiration", clean(texts->at(rd32(engine, 0x0C))));
            num("powertrain.sound_id", engine[0x18] | engine[0x19] << 8);
        }
        static const char* kDrive[] = {"FR", "FF", "AWD", "MR", "RR"};
        if (dt->drive <= 4) put("drivetrain.drive", kDrive[dt->drive]);
        if (dt->drive == 2) num("drivetrain.front_torque_pct", dt->front_torque_pct);
        if (ge && ge->gears > 0 && ge->gears <= 11) {
            std::vector<double> ratios;
            double final_drive = ge->final_drive / 1000.0, reverse = ge->reverse / 1000.0;
            if (ge->computed) { // (made by the program for the car as sold, as gt4_to_gt3 takes them)
                sim::Equipment e;
                if (sim::stock_car(sdb, program, c.label, e)) {
                    for (int i = 1; i <= ge->gears; ++i) ratios.push_back(e.h(sim::Equipment::GearRatios + 2 * u32(i)) / 1000.0);
                    reverse = std::abs(int16_t(e.h(sim::Equipment::GearRatios))) / 1000.0;
                    final_drive = e.h(sim::Equipment::FinalDrive) / 1000.0;
                }
            } else {
                for (int i = 0; i < ge->gears; ++i) ratios.push_back(ge->ratio[size_t(i)] / 1000.0);
            }
            if (int(ratios.size()) == ge->gears && std::all_of(ratios.begin(), ratios.end(), [](double r) { return r > 0.1 && r < 60; })) {
                std::string g;
                for (const double r : ratios) g += (g.empty() ? "" : " ") + fmt(r, 3);
                put("drivetrain.gears", g);
                num("drivetrain.final_drive", final_drive, 3);
                if (reverse < 60) num("drivetrain.reverse", reverse, 3);
            }
        }
        std::printf("%s\n", line.c_str());
    }
    return 0;
}

int gt3port_main(int argc, char** argv) {
    const std::string mode = argc > 1 ? argv[1] : "";
    std::vector<std::string> rest;
    for (int i = 2; i < argc; ++i) rest.push_back(argv[i]);
    try {
        if (mode == "list" && rest.size() == 2 && (rest[0] == "gt3" || rest[0] == "gt4"))
            return rest[0] == "gt3" ? list_gt3_cars(rest[1]) : list_gt4_cars(rest[1]);
        if (mode == "specs" && rest.size() == 2 && (rest[0] == "gt3" || rest[0] == "gt4"))
            return rest[0] == "gt3" ? gt3_specs(rest[1]) : gt4_specs(rest[1]);
        if (mode == "pictures" && rest.size() == 5 && rest[0] == "gt3") return gt3_pictures(rest[1], rest[2], rest[3], rest[4]);
        if (mode == "pictures" && rest.size() == 4 && rest[0] == "glb") return car_pictures(rest[1], rest[2], rest[3]);
        if (mode == "gt3-to-gt4" && rest.size() >= 4)
            return gt3_to_gt4(rest[0], rest[1], rest[2], std::vector<std::string>(rest.begin() + 3, rest.end()));
        if (mode == "gt4-to-gt3" && rest.size() >= 4)
            return gt4_to_gt3(rest[0], rest[1], rest[2], std::vector<std::string>(rest.begin() + 3, rest.end()));
        if (mode == "list-courses" && rest.size() == 1) return list_gt4_courses(rest[0]);
        if (mode == "gt4-courses" && rest.size() >= 4)
            return gt4_courses(rest[0], rest[1], rest[2], std::vector<std::string>(rest.begin() + 3, rest.end()));
        if (mode == "pcsx2-pack" && rest.size() == 3) return pcsx2_gt4(rest[0], rest[1], rest[2]);
        if (mode == "tex-pcsx2" && rest.size() == 3) return pcsx2_gt3(rest[0], rest[1], rest[2]);
        if (mode == "render" && rest.size() >= 2) { // (a glTF body as GT3 Revisited loads it, drawn: for checking a conversion)
            const std::optional<Bytes> glb = read_file(rest[0]);
            if (!glb) throw std::runtime_error(rest[0] + " not read");
            const gt3r::scene::Model m = gt3r::load_glb(*glb, {}, "body");
            return write_png(rest[1], render_car(m, 960, 600, rest.size() > 2 ? std::stof(rest[2]) : 35.0f)) ? 0 : 1;
        }
        if (argc == 4 && mode != "list" && mode != "specs" && mode != "pictures" && mode != "gt3-to-gt4" && mode != "gt4-to-gt3" && mode != "gt4-courses" && mode != "render") return run(argv[1], argv[2], argv[3]);
    } catch (const std::exception& e) {
        std::fprintf(stderr, "error: %s\n", e.what());
        return 1;
    }
    std::fprintf(stderr, "usage: gtcarport <GT3 disc.iso|.chd> <car mod folder> <out folder>\n"
                         "         a GT4 Revisited car mod (exported cars) as a car mod of GT3 Revisited\n"
                         "       gtcarport list gt3|gt4 <disc>\n"
                         "         the disc's cars: label, name, maker, year (tab-separated)\n"
                         "       gtcarport specs gt3|gt4 <disc>\n"
                         "         the disc's cars with their figures as a car file's keys (tab-separated)\n"
                         "       gtcarport pictures gt3 <disc> <label> <out folder> <name> | pictures glb <body.glb> <out folder> <name>\n"
                         "         a car's GT3 dealer pictures: <name>.png and <name>_thumb.png\n"
                         "       gtcarport gt3-to-gt4 <GT3 disc> <GT4 disc> <out folder> <label>... | all\n"
                         "         Gran Turismo 3 cars as a car mod of GT4 Revisited\n"
                         "       gtcarport gt4-to-gt3 <GT4 disc> <GT3 disc> <out folder> <label>... | all\n"
                         "         Gran Turismo 4 cars as a car mod of GT3 Revisited\n"
                         "       gtcarport list-courses <GT4 disc>\n"
                         "         the disc's circuits: label, name, surface (tab-separated)\n"
                         "       gtcarport gt4-courses <GT4 disc> <GT3 disc> <out folder> <label>... | all\n"
                         "         Gran Turismo 4 circuits as a course mod of GT3 Revisited\n"
                         "       gtcarport pcsx2-pack <GT4 disc> <PCSX2 pack folder> <mod folder>\n"
                         "       gtcarport tex-pcsx2 <GT3 disc> <PCSX2 pack folder> <mod folder>\n"
                         "         a PCSX2 texture pack as a mod of GT4 / GT3 Revisited (as gt4tool / gt3tool convert it)\n");
    return 2;
}


} // namespace gt4r::tool

#ifdef GTCARPORT_LIBRARY
// Android: the player's disc images are documents the app may read (content URIs), not files this process may open
// by path. The app names one "/gtmm-content/<percent-encoded URI>" and opens it for the converter: SDL, linked in,
// opens files with fopen64, which this library defines for itself (hidden, so only the converter's own calls reach it).
extern "C" {
static int (*gtcarport_opener)(const char*) = nullptr;

__attribute__((visibility("default"))) void gtcarport_set_opener(int (*opener)(const char* uri)) {
    gtcarport_opener = opener;
}

__attribute__((visibility("hidden"))) FILE* fopen64(const char* path, const char* mode) {
    static const char prefix[] = "/gtmm-content/";
    if (gtcarport_opener && path && std::strncmp(path, prefix, sizeof prefix - 1) == 0) {
        if (mode[0] != 'r' || std::strchr(mode, '+')) {
            errno = EACCES;
            return nullptr;
        }
        const int fd = gtcarport_opener(path + sizeof prefix - 1);
        if (fd < 0) {
            errno = ENOENT;
            return nullptr;
        }
        FILE* file = fdopen(fd, mode);
        if (!file) close(fd);
        return file;
    }
    using Open = FILE* (*)(const char*, const char*);
    static const Open real = reinterpret_cast<Open>(dlsym(RTLD_NEXT, "fopen64"));
    return real(path, mode);
}

__attribute__((visibility("hidden"))) FILE* fopen(const char* path, const char* mode) { return fopen64(path, mode); }
}

// Android: the program as a library call. Its report goes to standard output and error, as the program's does.
extern "C" __attribute__((visibility("default"))) int gtcarport_run(int argc, char** argv) {
    gt3r::log_set_level(gt3r::LogLevel::Warn);
    return gt4r::tool::gt3port_main(argc, argv);
}
#else
int main(int argc, char** argv) {
    gt3r::log_set_level(gt3r::LogLevel::Warn);
    return gt4r::tool::gt3port_main(argc, argv);
}
#endif
