#include "../carport.h"
#include "base/config.h"
#include "formats/model/gltf.h"
#include "formats/model/gltf_export.h"

#include <cmath>
#include <cstdio>
#include <stdexcept>

using namespace gt4r::tool;
using namespace gt3r;

static void check(bool ok, const char* message) {
    if (!ok)
        throw std::runtime_error(message);
}

static scene::Model triangle_model(int triangles = 1) {
    scene::Model m;
    scene::Texture t;
    t.name = "same_name", t.width = t.height = 1, t.rgba = {0xFF101010};
    m.textures.push_back(t);
    scene::Mesh mesh;
    for (int i = 0; i < triangles; ++i) {
        for (int k = 0; k < 3; ++k) {
            scene::Vertex v;
            v.pos[0] = float(i) + (k == 1 ? 0.1f : 0), v.pos[1] = k == 2 ? 0.1f : 0;
            mesh.indices.push_back(u32(mesh.vertices.size()));
            mesh.vertices.push_back(v);
        }
    }
    scene::Primitive p;
    p.texture = 0, p.index_count = u32(mesh.indices.size());
    mesh.primitives.push_back(p);
    m.meshes.push_back(mesh);
    return m;
}

static void lamp_roundtrip() {
    race::LampDefs defs;
    race::LampDef d;
    d.rec.pos = {0.7f, 0.8f, 2}, d.rec.test = {0.7f, 0.8f, 2.1f};
    d.rec.xaxis = {1.6f, 0.1f, 0}, d.rec.view_axis = {0.1f, 0.2f, -0.8f};
    d.rec.a = 2.1f, d.rec.b = 0.25f, d.rec.rgb = {1, 0.2f, 0.05f};
    d.rec.exponent = 16, d.rec.fade = true, d.flash = 2, d.flash_phase = 0.25f, d.spoiler = true;
    defs[2].push_back(d); // no heads or tails: must clear all donor lamps in those lists
    IniDocument ini;
    write_lamps(ini, defs, 0.15f);
    race::ModLamps spec;
    for (const char* name : race::kLampListNames) {
        const auto value = ini.get("lamps", name);
        check(value.has_value(), "missing explicit lamp list");
        std::string error;
        check(race::parse_lamps_key(spec, name, *value, &error) == 1, error.c_str());
    }
    const auto restored = race::resolve_lamps(spec, {}, 0.15f);
    check(restored[0].empty() && restored[1].empty() && restored[2].size() == 1, "donor lamp leaked");
    const auto& r = restored[2][0];
    auto near = [](float a, float b) { return std::abs(a - b) < 1e-5f; };
    check(near(r.rec.pos.x, d.rec.pos.x) && near(r.rec.pos.y, d.rec.pos.y) && near(r.rec.pos.z, d.rec.pos.z), "lamp coordinate transform");
    check(near(r.rec.test.z, d.rec.test.z) && near(r.rec.view_axis.z, d.rec.view_axis.z) && near(r.rec.xaxis.x, d.rec.xaxis.x),
          "lamp direction/occlusion lost");
    check(near(r.rec.a, d.rec.a) && near(r.rec.b, d.rec.b) && r.rec.rgb == d.rec.rgb && r.rec.exponent == d.rec.exponent,
          "lamp appearance lost");
    check(r.rec.fade && r.flash == 2 && near(r.flash_phase, 0.25f) && r.spoiler, "lamp flags lost");
}

int main() {
    try {
        check(gt3_reverse_ratio(3.25) == -3.25 && gt3_reverse_ratio(-3.25) == -3.25, "reverse must be negative for either source sign");
        lamp_roundtrip();
        auto off = triangle_model(), on = off;
        on.textures[0].rgba[0] = 0xFF8080FF; // same name, different CLUT
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives[0].material.lamp_emission[0] > 0, "same-name palette swap missed");
        off = triangle_model();
        off.textures[0].width = 2;
        off.textures[0].rgba.push_back(0xFF8080FF);
        on = off;
        on.meshes[0].vertices[0].uv[0] = 0.75f;
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives[0].material.lamp_emission[0] > 0, "UV-switched lens missed");
        off = triangle_model();
        off.textures[0].width = 2;
        off.textures[0].rgba.push_back(0xFF101010);
        on = off;
        on.textures[0].rgba[1] = 0xFF8080FF; // lens elsewhere in the same atlas
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives[0].material.lamp_emission[0] == 0, "unaffected atlas region lit as a lamp");
        off = triangle_model(3), on = off;
        on.textures.push_back(on.textures[0]);
        on.textures[1].rgba[0] = 0xFF8080FF;
        on.meshes[0].primitives[0].index_count = 6;
        auto trim = on.meshes[0].primitives[0];
        trim.first_index = 6, trim.index_count = 3;
        on.meshes[0].primitives[0].texture = 1;
        on.meshes[0].primitives.push_back(trim);
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives.size() == 2, "lens must split from surrounding trim");
        check(off.meshes[0].primitives[0].index_count == 3 && off.meshes[0].primitives[0].material.lamp_emission[0] == 0,
              "trim lit with majority lens");
        // Two pictures on one triangle (a sticker over its panel), alike with the brake on: neither is a lamp.
        off = triangle_model();
        off.textures.push_back(off.textures[0]);
        off.textures[1].rgba[0] = 0xFF30C030;
        off.meshes[0].primitives.push_back(off.meshes[0].primitives[0]);
        off.meshes[0].primitives[1].texture = 1;
        on = off;
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives[0].material.lamp_emission[0] == 0 && off.meshes[0].primitives[1].material.lamp_emission[0] == 0,
              "a sticker over its panel lit as a lamp");
        on.textures[1].rgba[0] = 0xFF40FFFF;
        tag_lamps(off, on, true);
        check(off.meshes[0].primitives[0].material.lamp_emission[0] == 0 && off.meshes[0].primitives[1].material.lamp_emission[0] > 0,
              "the lens over its panel missed");
        // The lit picture's own light, in a shape that is black until the brake is down.
        add_brake_glow(off, on);
        check(off.meshes.size() == 2 && off.textures.size() == 3, "brake glow missing");
        check(off.textures[2].rgba[0] == 0xFF103FCFu && off.textures[2].name.rfind(kBrakeGlowTexture, 0) == 0, "brake glow is not lit less unlit");
        const auto& glow = off.meshes[1].primitives[0];
        check((glow.flags & scene::kAdditive) && glow.material.ambient[0] == 0 && glow.material.diffuse[0] == 0 && glow.material.emission[0] == 0 &&
                  glow.material.lamp_emission[0] == 1, "brake glow shows without the brake");
        bool dark = false;
        for (const auto& mesh : load_glb(export_glb(off)).meshes)
            for (const auto& p : mesh.primitives)
                dark |= (p.flags & scene::kAdditive) && p.material.ambient[0] == 0 && p.material.emission[0] == 0 && p.material.lamp_emission[0] == 1;
        check(dark, "GLB export/import lost the brake glow");
        auto night = triangle_model(2);
        night.meshes[0].primitives[0].index_count = 3;
        night.meshes[0].primitives[0].material.valid = true;
        night.meshes[0].primitives[0].material.lamp_emission[0] = 1.2f;
        auto centre = night.meshes[0].primitives[0];
        centre.first_index = 3;
        night.meshes[0].primitives.push_back(centre);
        race::LampDefs lamps;
        race::LampDef tail;
        tail.rec.pos = {0, 0, 0};
        lamps[1].push_back(tail);
        light_tails(night, lamps);
        check(night.meshes[0].primitives[0].material.emission[0] > 0, "tail baseline missing");
        check(night.meshes[0].primitives[1].material.emission[0] == 0, "separate centre brake light lit as tail");
        const auto loaded = load_glb(export_glb(night));
        bool baseline = false, dynamic = false;
        for (const auto& mesh : loaded.meshes)
            for (const auto& p : mesh.primitives) {
                baseline |= p.material.emission[0] > 0;
                dynamic |= p.material.lamp_emission[0] > 0;
            }
        check(baseline && dynamic, "GLB export/import lost night or dynamic brake light");
        std::puts("Conversion regression tests passed");
        return 0;
    } catch (const std::exception& e) {
        std::fprintf(stderr, "FAIL: %s\n", e.what());
        return 1;
    }
}
