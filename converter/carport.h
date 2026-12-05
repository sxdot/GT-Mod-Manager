#pragma once

// What gtcarport's converters share (gtcarport.cpp: GT4 Revisited cars as GT3 Revisited ones; gt3togt4.cpp: GT3 disc
// cars as GT4 Revisited ones; render.cpp: a car's dealer pictures).

#include "gt4r/base/types.h"
#include "scene/model.h"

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

// The modes (gt3togt4.cpp).
int list_gt3_cars(const std::string& gt3_disc);
int gt3_to_gt4(const std::string& gt3_disc, const std::string& gt4_disc, const std::string& out, const std::vector<std::string>& labels);

} // namespace gt4r::tool
