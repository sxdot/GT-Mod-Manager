#include "base/config.h"
#include "carport.h"
#include "formats/texture_pack.h"
#include "race/car_lamp_list.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <map>
#include <set>

namespace gt4r::tool {

// GT4 lights a lamp by drawing its lens with another picture (the brake lamps under callback 0 or the script's `brake`, the
// lamps under callback 7 or `timezone`); GT3 Revisited lights the materials named brake_* (while braking) and lamp_*
// (always). The body is built again with the brake on and with the lamps on; a shape whose triangles take another picture
// there is that lamp's lens, and its material becomes one GT3 Revisited lights.
void tag_lamps(gt3r::scene::Model& m, const gt3r::scene::Model& lit, bool brake) {
    using Key = std::array<long, 9>;
    auto tri_key = [](const gt3r::scene::Mesh& mesh, u32 i) {
        std::array<std::array<long, 3>, 3> k;
        for (int c = 0; c < 3; ++c) {
            const gt3r::scene::Vertex& v = mesh.vertices[mesh.indices[i + u32(c)]];
            const auto& t = mesh.transform;
            const float x = t[0] * v.pos[0] + t[4] * v.pos[1] + t[8] * v.pos[2] + t[12];
            const float y = t[1] * v.pos[0] + t[5] * v.pos[1] + t[9] * v.pos[2] + t[13];
            const float z = t[2] * v.pos[0] + t[6] * v.pos[1] + t[10] * v.pos[2] + t[14];
            k[size_t(c)] = {std::lround(x * 500), std::lround(y * 500), std::lround(z * 500)};
        }
        std::sort(k.begin(), k.end());
        return Key{k[0][0], k[0][1], k[0][2], k[1][0], k[1][1], k[1][2], k[2][0], k[2][1], k[2][2]};
    };
    // Texture names are not content: palette/CLUT swaps often keep the same name.
    auto pictures = [](const gt3r::scene::Model& model) {
        std::vector<u64> keys;
        for (const auto& t : model.textures)
            keys.push_back(t.rgba.size() >= size_t(t.width) * t.height && t.width && t.height
                               ? gt3r::texture_pack::key_of(t.width, t.height, t.rgba.data())
                               : 0);
        return keys;
    };
    const auto off_pictures = pictures(m), on_pictures = pictures(lit);
    struct Appearance {
        u64 key = 0;
        int texture = -1;
        std::array<std::array<long, 5>, 3> vertices{};
    };
    auto appearance = [](const gt3r::scene::Mesh& mesh, u32 i, int texture, const std::vector<u64>& keys) {
        Appearance a;
        a.texture = texture;
        a.key = texture >= 0 && size_t(texture) < keys.size() ? keys[size_t(texture)] : 0;
        for (u32 k = 0; k < 3; ++k) {
            const auto& v = mesh.vertices[mesh.indices[i + k]];
            a.vertices[k] = {std::lround(v.pos[0] * 500), std::lround(v.pos[1] * 500), std::lround(v.pos[2] * 500),
                             std::lround(v.uv[0] * 65536), std::lround(v.uv[1] * 65536)};
        }
        std::sort(a.vertices.begin(), a.vertices.end());
        return a;
    };
    auto sampled_change = [&](const Appearance& off, const Appearance& on) {
        if (off.key == on.key && off.vertices == on.vertices)
            return false;
        auto texel = [](const gt3r::scene::Model& model, int texture, float u, float v) -> u32 {
            if (texture < 0 || size_t(texture) >= model.textures.size())
                return 0xFFFFFFFFu;
            const auto& t = model.textures[size_t(texture)];
            if (!t.width || !t.height || t.rgba.size() < size_t(t.width) * t.height)
                return 0xFFFFFFFFu;
            auto coord = [](float x, u32 size, bool clamp) {
                x = clamp ? std::clamp(x, 0.0f, 1.0f) : x - std::floor(x);
                return std::min(size - 1, u32(x * size));
            };
            return t.rgba[size_t(coord(v, t.height, t.clamp_v)) * t.width + coord(u, t.width, t.clamp_u)];
        };
        // A palette can change just one lens in a body-wide atlas. Compare what this
        // triangle samples, not every texel of the shared picture (which lights the bumper).
        constexpr int steps = 8;
        for (int i = 0; i <= steps; ++i)
            for (int j = 0; j <= steps - i; ++j) {
                const float w[3] = {float(i) / steps, float(j) / steps, float(steps - i - j) / steps};
                float uv[2][2] = {};
                for (int k = 0; k < 3; ++k)
                    for (int axis = 0; axis < 2; ++axis) {
                        uv[0][axis] += w[k] * off.vertices[size_t(k)][size_t(3 + axis)] / 65536;
                        uv[1][axis] += w[k] * on.vertices[size_t(k)][size_t(3 + axis)] / 65536;
                    }
                const u32 a = texel(m, off.texture, uv[0][0], uv[0][1]);
                const u32 b = texel(lit, on.texture, uv[1][0], uv[1][1]);
                if ((a >> 24 || b >> 24) && a != b)
                    return true;
            }
        return false;
    };
    std::map<Key, Appearance> lit_tris;
    for (const gt3r::scene::Mesh& mesh : lit.meshes)
        for (const gt3r::scene::Primitive& p : mesh.primitives) {
            if (p.flags & (gt3r::scene::kEnvironmentMap | gt3r::scene::kAdditive))
                continue;
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3)
                lit_tris[tri_key(mesh, i)] = appearance(mesh, i, p.texture, on_pictures);
        }
    // The shapes only the lit body draws: their triangles' centres, in 3 cm cells.
    std::set<Key> own_tris;
    for (const gt3r::scene::Mesh& mesh : m.meshes)
        for (const gt3r::scene::Primitive& p : mesh.primitives)
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3)
                own_tris.insert(tri_key(mesh, i));
    std::set<std::array<long, 3>> glow;
    for (const gt3r::scene::Mesh& mesh : lit.meshes)
        for (const gt3r::scene::Primitive& p : mesh.primitives) {
            if (p.flags & gt3r::scene::kEnvironmentMap)
                continue;
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3) {
                if (own_tris.count(tri_key(mesh, i)))
                    continue;
                float c[3] = {0, 0, 0};
                for (int v = 0; v < 3; ++v)
                    for (int a = 0; a < 3; ++a)
                        c[a] += mesh.vertices[mesh.indices[i + u32(v)]].pos[a] / 3;
                glow.insert({std::lround(c[0] / 0.03f), std::lround(c[1] / 0.03f), std::lround(c[2] / 0.03f)});
            }
        }
    auto light = [&](gt3r::scene::Primitive& p) {
        p.flags &= ~(gt3r::scene::kTintable | gt3r::scene::kUnlit);
        p.material.valid = true;
        for (int k = 0; k < 3; ++k)
            p.material.lamp_emission[k] = 0;
        if (brake)
            p.material.lamp_emission[0] = 1.2f, p.material.lamp_emission[1] = 0.25f;
        else
            for (float& e : p.material.emission)
                e = 0.6f;
    };
    for (gt3r::scene::Mesh& mesh : m.meshes) {
        std::vector<gt3r::scene::Primitive> split; // lenses cut out of a larger shape, lit
        for (gt3r::scene::Primitive& p : mesh.primitives) {
            if (p.flags & (gt3r::scene::kEnvironmentMap | gt3r::scene::kAdditive))
                continue;
            if (p.material.valid && (p.material.lamp_emission[0] > 0 || (!brake && p.material.emission[0] > 0.5f)))
                continue; // tagged already
            u32 all = 0;
            std::vector<bool> under; // per triangle: lit, it takes another picture or has a shape of its own over it (a glow)
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3) {
                float c[3] = {0, 0, 0};
                for (int v = 0; v < 3; ++v)
                    for (int a = 0; a < 3; ++a)
                        c[a] += mesh.vertices[mesh.indices[i + u32(v)]].pos[a] / 3;
                const std::array<long, 3> cell{std::lround(c[0] / 0.03f), std::lround(c[1] / 0.03f), std::lround(c[2] / 0.03f)};
                bool hit = false;
                for (long dx = -1; dx <= 1 && !hit; ++dx)
                    for (long dy = -1; dy <= 1 && !hit; ++dy)
                        for (long dz = -1; dz <= 1 && !hit; ++dz)
                            hit = glow.count({cell[0] + dx, cell[1] + dy, cell[2] + dz}) > 0;
                const bool empty = mesh.indices[i] == mesh.indices[i + 1] && mesh.indices[i] == mesh.indices[i + 2];
                const auto it = empty ? lit_tris.end() : lit_tris.find(tri_key(mesh, i));
                const bool other = it != lit_tris.end() && sampled_change(appearance(mesh, i, p.texture, off_pictures),
                                                                          it->second); // drawn with another picture when lit
                under.push_back(!empty && (hit || other));
                if (empty)
                    continue;
                ++all;
            }
            if (!all)
                continue;
            const u32 n_under = u32(std::count(under.begin(), under.end(), true));
            // Never light the surrounding bumper just because a majority of a primitive is lens.
            if (n_under == under.size()) {
                light(p);
                continue;
            }
            if (n_under == 0)
                continue;
            // Part of a larger shape (the lens with the bumper round it): its triangles that light go to the shape's end,
            // a lit shape of their own.
            std::vector<u32> keep, lens;
            for (size_t t = 0; t < under.size(); ++t)
                for (u32 c = 0; c < 3; ++c)
                    (under[t] ? lens : keep).push_back(mesh.indices[p.first_index + u32(3 * t) + c]);
            std::copy(keep.begin(), keep.end(), mesh.indices.begin() + p.first_index);
            std::copy(lens.begin(), lens.end(), mesh.indices.begin() + p.first_index + u32(keep.size()));
            gt3r::scene::Primitive q = p;
            q.first_index = p.first_index + u32(keep.size()), q.index_count = u32(lens.size());
            p.index_count = u32(keep.size());
            light(q);
            split.push_back(q);
        }
        mesh.primitives.insert(mesh.primitives.end(), split.begin(), split.end());
    }
}

void light_tails(gt3r::scene::Model& model, const gt3r::race::LampDefs& lamps, float ground) {
    for (auto& mesh : model.meshes)
        for (auto& p : mesh.primitives)
            if (std::max({p.material.lamp_emission[0], p.material.lamp_emission[1], p.material.lamp_emission[2]}) > 0) {
                // A separate centre brake light must stay dark until braking. Only lenses close to
                // a source tail lamp get the night baseline (the brake list alone is not enough).
                bool tail = false;
                for (u32 i = p.first_index; i < p.first_index + p.index_count && i < mesh.indices.size() && !tail; ++i) {
                    const auto& v = mesh.vertices[mesh.indices[i]];
                    const auto& t = mesh.transform;
                    const float x = t[0] * v.pos[0] + t[4] * v.pos[1] + t[8] * v.pos[2] + t[12];
                    const float y = t[1] * v.pos[0] + t[5] * v.pos[1] + t[9] * v.pos[2] + t[13];
                    const float z = t[2] * v.pos[0] + t[6] * v.pos[1] + t[10] * v.pos[2] + t[14];
                    for (const auto& d : lamps[1]) {
                        const float dx = x - d.rec.pos.x, dy = y - d.rec.pos.y - ground, dz = z - d.rec.pos.z;
                        tail |= dx * dx + dy * dy + dz * dz < 0.15f * 0.15f;
                    }
                }
                if (!tail)
                    continue;
                // Change the model's actual lighting state, which modern exporters preserve in gt3r extras.
                // A JSON emissiveFactor alone is overridden by those extras when the game reloads the GLB.
                p.material.emission[0] = std::max(p.material.emission[0], 0.2f);
                p.material.emission[1] = std::max(p.material.emission[1], 0.04f);
                p.material.emission[2] = std::max(p.material.emission[2], 0.02f);
            }
}

void write_lamps(gt3r::IniDocument& ini, const gt3r::race::LampDefs& lamps, float ground) {
    const auto encoded = gt3r::IniDocument::parse(gt3r::race::format_lamps(lamps, ground));
    for (const char* name : gt3r::race::kLampListNames)
        ini.set("lamps", name, encoded.get("lamps", name).value_or(""));
}

} // namespace gt4r::tool
