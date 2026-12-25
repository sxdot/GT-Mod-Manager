#pragma once

// What gtcarport's converters share (gtcarport.cpp: GT4 Revisited cars as GT3 Revisited ones; gt3togt4.cpp: GT3 disc
// cars as GT4 Revisited ones; render.cpp: a car's dealer pictures).

#include "gt4r/base/types.h"
#include "scene/model.h"
#include "race/car_lamp_list.h"

namespace gt3r { class IniDocument; }

#include <functional>
#include <cmath>
#include <optional>
#include <string>
#include <vector>

namespace gt4r::tool {

struct Picture {
    u32 w = 0, h = 0;
    std::vector<u32> rgba; // R in the low byte
};

std::vector<std::string> files_in(const std::string& dir);
u32 rd32(ByteSpan b, size_t o);
std::string upper(std::string s);
std::string fmt(double v, int decimals = 0);

// A texture set's first picture; none when the file is missing or not a set.
std::optional<Picture> tex1_picture(const std::optional<Bytes>& f);
std::optional<Picture> read_tex1(const std::string& path);
std::optional<Picture> read_png(const std::string& path);
// The picture fitted into w x h (its proportions kept, centred) over `fill`, bilinear.
Picture fit(const Picture& src, u32 w, u32 h, u32 fill);
bool write_png(const std::string& path, const Picture& p);

// Marks the lenses that `lit` (the same body with the brake lamps, or the lamps, on) draws with another picture as lamps
// (brake: lit while braking; else self-lit), as GT3 Revisited's glTF materials name them.
void tag_lamps(gt3r::scene::Model& m, const gt3r::scene::Model& lit, bool brake);

// The light GT4's lit brake lenses (`lit`: the same body with the brake on) have over the unlit ones, as shapes of their own
// that GT3 Revisited adds while braking. After tag_lamps(m, lit, true).
void add_brake_glow(gt3r::scene::Model& m, const gt3r::scene::Model& lit);
inline constexpr const char* kBrakeGlowTexture = "brake_glow_"; // its pictures' names begin with it

// A car seen from the front three-quarters as the games' dealer pictures show it: w x h, a transparent background with a
// soft ground shadow (render.cpp). `azimuth_deg`: how far round from straight ahead the camera stands.
Picture render_car(const gt3r::scene::Model& car, u32 w, u32 h, float azimuth_deg = 35);

// The engine's export_glb with each part (primitive) holding only the vertices it draws. export_glb shares one vertex list
// between a mesh's parts, and the games load that whole list again for each part: a body of 80 parts took 80 times the memory.
Bytes compact_glb(const gt3r::scene::Model& m, bool rim = false);
// Add the dim tail glow without discarding the dynamic brake emission.
void light_tails(gt3r::scene::Model& model, const gt3r::race::LampDefs& lamps, float ground = 0);
// GT3R uses the ratio sign for direction; GT4 stores a positive magnitude.
inline double gt3_reverse_ratio(double ratio) { return -std::abs(ratio); }
// Every lamp field, including explicitly empty lists, in the exported body frame.
void write_lamps(gt3r::IniDocument& ini, const gt3r::race::LampDefs& lamps, float ground = 0);
// A wheel's rim in the engine's rim frame, its materials named for the rim loader.
Bytes rim_glb(const gt3r::scene::Model& rim);
// A mod wheel's label (at most 32 characters) for a car's own rim: `prefix` and the car's label.
std::string rim_label(const std::string& prefix, const std::string& car);

// The modes (gt3togt4.cpp).
int list_gt3_cars(const std::string& gt3_disc);
// The figures of every car of a disc as a car file's keys (the app's Hybrid and INI Editor pages): a line per car, its
// label, name, maker and year, then section.key=value fields, all separated by tabs.
int gt3_specs(const std::string& gt3_disc);
// A GT3 disc car's dealer pictures as a mod car's [dealer] picture and thumb: <out>/<name>.png and <out>/<name>_thumb.png,
// the disc's own where its menus have them, else drawn from the car's model. `car_pictures`: the same of a glTF body.
int gt3_pictures(const std::string& gt3_disc, const std::string& label, const std::string& out, const std::string& name);
int car_pictures(const std::string& glb, const std::string& out, const std::string& name);
int gt3_to_gt4(const std::string& gt3_disc, const std::string& gt4_disc, const std::string& out, const std::vector<std::string>& labels);
// Circuits of a GT4 disc for GT3 Revisited (courses.cpp).
int list_gt4_courses(const std::string& gt4_disc);
int gt4_courses(const std::string& gt4_disc, const std::string& gt3_disc, const std::string& out, const std::vector<std::string>& labels);
// PCSX2 texture packs converted with the game's disc (pcsx2.cpp): GT4 Revisited's `gt4tool pcsx2-pack` and GT3 Revisited's
// `gt3tool tex-pcsx2`, with the same arguments.
int pcsx2_gt4(const std::string& disc, const std::string& pack, const std::string& mod);
int pcsx2_gt3(const std::string& disc, const std::string& pack, const std::string& mod);

} // namespace gt4r::tool
