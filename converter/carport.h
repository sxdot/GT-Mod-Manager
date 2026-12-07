#pragma once

// What gtcarport's converters share (gtcarport.cpp: GT4 Revisited cars as GT3 Revisited ones; gt3togt4.cpp: GT3 disc
// cars as GT4 Revisited ones; render.cpp: a car's dealer pictures).

#include "gt4r/base/types.h"
#include "scene/model.h"

#include <functional>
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

// A car seen from the front three-quarters as the games' dealer pictures show it: w x h, a transparent background with a
// soft ground shadow (render.cpp). `azimuth_deg`: how far round from straight ahead the camera stands.
Picture render_car(const gt3r::scene::Model& car, u32 w, u32 h, float azimuth_deg = 35);

// The engine's export_glb with each part (primitive) holding only the vertices it draws. export_glb shares one vertex list
// between a mesh's parts, and the games load that whole list again for each part: a body of 80 parts took 80 times the memory.
Bytes compact_glb(const gt3r::scene::Model& m);
// A binary glTF file with its JSON changed by `edit` (which says whether it changed it); empty when not.
Bytes with_glb_json(const Bytes& glb, const std::function<bool(std::string&)>& edit);
// A body for dusk and night whose brake lenses (brake_*) also glow as tail lamps; empty when it has none.
Bytes with_lit_tails(const Bytes& glb);
// A wheel's rim (the engine's rim frame) as a mod wheel's glTF rim, its materials named for the rim loader; `shiny`: it
// draws reflection passes (its opaque surfaces become "chrome_").
Bytes rim_glb(const gt3r::scene::Model& rim, bool shiny);
// A mod wheel's label (at most 32 characters) for a car's own rim: `prefix` and the car's label.
std::string rim_label(const std::string& prefix, const std::string& car);

// The modes (gt3togt4.cpp).
int list_gt3_cars(const std::string& gt3_disc);
int gt3_to_gt4(const std::string& gt3_disc, const std::string& gt4_disc, const std::string& out, const std::vector<std::string>& labels);
// Circuits of a GT4 disc for GT3 Revisited (courses.cpp).
int list_gt4_courses(const std::string& gt4_disc);
int gt4_courses(const std::string& gt4_disc, const std::string& gt3_disc, const std::string& out, const std::vector<std::string>& labels);
// PCSX2 texture packs converted with the game's disc (pcsx2.cpp): GT4 Revisited's `gt4tool pcsx2-pack` and GT3 Revisited's
// `gt3tool tex-pcsx2`, with the same arguments.
int pcsx2_gt4(const std::string& disc, const std::string& pack, const std::string& mod);
int pcsx2_gt3(const std::string& disc, const std::string& pack, const std::string& mod);

} // namespace gt4r::tool
