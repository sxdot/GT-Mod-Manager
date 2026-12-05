// A car's dealer picture, drawn in software: the model seen from the front three-quarters, slightly above, textured and lit
// with one light, over a transparent background with a soft ground shadow (as Gran Turismo 4's car_pict and car_mini
// pictures are). Rendered at three times the size and averaged down.

#include "carport.h"

#include <algorithm>
#include <cmath>
#include <vector>

namespace gt4r::tool {

namespace {

struct V3 {
    float x, y, z;
};
V3 operator-(V3 a, V3 b) { return {a.x - b.x, a.y - b.y, a.z - b.z}; }
float dot(V3 a, V3 b) { return a.x * b.x + a.y * b.y + a.z * b.z; }
V3 cross(V3 a, V3 b) { return {a.y * b.z - a.z * b.y, a.z * b.x - a.x * b.z, a.x * b.y - a.y * b.x}; }
V3 norm(V3 a) {
    const float l = std::sqrt(dot(a, a));
    return l > 1e-9f ? V3{a.x / l, a.y / l, a.z / l} : V3{0, 1, 0};
}

V3 apply(const std::array<float, 16>& m, const float p[3], float w) {
    return {m[0] * p[0] + m[4] * p[1] + m[8] * p[2] + m[12] * w, m[1] * p[0] + m[5] * p[1] + m[9] * p[2] + m[13] * w,
            m[2] * p[0] + m[6] * p[1] + m[10] * p[2] + m[14] * w};
}

struct Texel {
    std::vector<u32> px;
    u32 w = 0, h = 0;
};

} // namespace

Picture render_car(const gt3r::scene::Model& car, u32 out_w, u32 out_h, float azimuth_deg) {
    using namespace gt3r::scene;
    constexpr u32 kSs = 3;
    const u32 W = out_w * kSs, H = out_h * kSs;

    // The camera: from the car's front left, 35 degrees round from straight ahead and 14 degrees above. The cars' front is
    // at -z in their own frame.
    const float az = azimuth_deg * 3.14159265f / 180.0f, el = 14.0f * 3.14159265f / 180.0f;
    const V3 back = norm({-std::sin(az) * std::cos(el), std::sin(el), -std::cos(az) * std::cos(el)}); // toward the camera
    const V3 right = norm(cross({0, 1, 0}, back)), up = cross(back, right);

    std::vector<Texel> tex(car.textures.size());
    for (size_t t = 0; t < car.textures.size(); ++t) tex[t] = {std::vector<u32>(car.textures[t].rgba.begin(), car.textures[t].rgba.end()), car.textures[t].width, car.textures[t].height};

    // The drawn triangles in the camera's frame.
    struct Tri {
        V3 p[3];
        float uv[3][2];
        u32 col[3];
        float shade;
        int texture;
        u32 flags;
    };
    std::vector<Tri> tris;
    const V3 light = norm({-0.4f, 0.9f, -0.5f});
    float lo_x = 1e9f, hi_x = -1e9f, lo_y = 1e9f, hi_y = -1e9f, ground = 1e9f;
    V3 centre{0, 0, 0};
    for (const Mesh& mesh : car.meshes) {
        if (mesh.lod != 0) continue;
        for (const Primitive& p : mesh.primitives) {
            if (p.flags & (kEnvironmentMap | kAdditive | kAlphaOnly | kDepthOnly | kMultiplyDest | kDestAlphaAdd)) continue;
            for (u32 i = p.first_index; i + 2 < p.first_index + p.index_count && i + 2 < mesh.indices.size(); i += 3) {
                Tri t{};
                V3 w[3];
                for (int k = 0; k < 3; ++k) {
                    const Vertex& v = mesh.vertices[mesh.indices[i + u32(k)]];
                    w[k] = apply(mesh.transform, v.pos, 1);
                    ground = std::min(ground, w[k].y);
                    t.uv[k][0] = v.uv[0], t.uv[k][1] = v.uv[1];
                    t.col[k] = v.color;
                    t.p[k] = {dot(w[k], right), dot(w[k], up), dot(w[k], back)};
                    lo_x = std::min(lo_x, t.p[k].x), hi_x = std::max(hi_x, t.p[k].x);
                    lo_y = std::min(lo_y, t.p[k].y), hi_y = std::max(hi_y, t.p[k].y);
                }
                const V3 n = norm(cross(w[1] - w[0], w[2] - w[0]));
                const float d = std::fabs(dot(n, light)); // (either side: winding differs between parts)
                t.shade = 0.62f + 0.48f * d;
                t.texture = p.texture;
                t.flags = p.flags;
                tris.push_back(t);
            }
        }
    }
    Picture out{out_w, out_h, std::vector<u32>(size_t(out_w) * out_h, 0)};
    if (tris.empty() || hi_x <= lo_x) return out;
    (void)centre;

    // Fitted: 92 % of the width, the car's lowest point a little above the bottom (room for the shadow).
    const float scale = std::min(0.92f * float(W) / (hi_x - lo_x), 0.80f * float(H) / (hi_y - lo_y));
    const float ox = float(W) * 0.5f - (lo_x + hi_x) * 0.5f * scale, oy = float(H) * 0.88f + lo_y * scale;
    auto screen = [&](V3 p) { return V3{ox + p.x * scale, oy - p.y * scale, p.z}; };

    std::vector<float> rgba(size_t(W) * H * 4, 0.0f);
    std::vector<float> depth(size_t(W) * H, -1e9f);

    // The ground shadow: an ellipse under the car, soft at its edge.
    {
        const V3 c = screen({(lo_x + hi_x) * 0.5f, lo_y, 0});
        const float rx = (hi_x - lo_x) * scale * 0.52f, ry = std::max(4.0f, rx * 0.16f);
        for (u32 y = 0; y < H; ++y)
            for (u32 x = 0; x < W; ++x) {
                const float dx = (float(x) - c.x) / rx, dy = (float(y) - c.y + ry * 0.3f) / ry, r = dx * dx + dy * dy;
                if (r >= 1) continue;
                const float a = 0.45f * (1 - r) * (1 - r);
                float* px = &rgba[(size_t(y) * W + x) * 4];
                px[3] = a;
            }
    }
    (void)ground;

    auto sample = [&](int t, float u, float v) -> std::array<float, 4> {
        if (t < 0 || size_t(t) >= tex.size() || tex[size_t(t)].px.empty()) return {1, 1, 1, 1};
        const Texel& tx = tex[size_t(t)];
        u -= std::floor(u), v -= std::floor(v);
        const u32 x = std::min(tx.w - 1, u32(u * float(tx.w))), y = std::min(tx.h - 1, u32(v * float(tx.h)));
        const u32 c = tx.px[size_t(y) * tx.w + x];
        return {float(c & 255) / 255, float(c >> 8 & 255) / 255, float(c >> 16 & 255) / 255, float(c >> 24) / 255};
    };

    auto draw = [&](const Tri& t, bool blended) {
        const V3 a = screen(t.p[0]), b = screen(t.p[1]), c = screen(t.p[2]);
        const float area = (b.x - a.x) * (c.y - a.y) - (b.y - a.y) * (c.x - a.x);
        if (std::fabs(area) < 1e-6f) return;
        const int x0 = std::max(0, int(std::floor(std::min({a.x, b.x, c.x})))), x1 = std::min(int(W) - 1, int(std::ceil(std::max({a.x, b.x, c.x}))));
        const int y0 = std::max(0, int(std::floor(std::min({a.y, b.y, c.y})))), y1 = std::min(int(H) - 1, int(std::ceil(std::max({a.y, b.y, c.y}))));
        for (int y = y0; y <= y1; ++y)
            for (int x = x0; x <= x1; ++x) {
                const float px = float(x) + 0.5f, py = float(y) + 0.5f;
                const float w0 = ((b.x - px) * (c.y - py) - (b.y - py) * (c.x - px)) / area;
                const float w1 = ((c.x - px) * (a.y - py) - (c.y - py) * (a.x - px)) / area;
                const float w2 = 1 - w0 - w1;
                if (w0 < 0 || w1 < 0 || w2 < 0) continue;
                const float z = w0 * a.z + w1 * b.z + w2 * c.z;
                float& dz = depth[size_t(y) * W + size_t(x)];
                if (z < dz) continue;
                std::array<float, 4> s = sample(t.texture, w0 * t.uv[0][0] + w1 * t.uv[1][0] + w2 * t.uv[2][0], w0 * t.uv[0][1] + w1 * t.uv[1][1] + w2 * t.uv[2][1]);
                for (int k = 0; k < 4; ++k)
                    s[size_t(k)] *= (w0 * float(t.col[0] >> (8 * k) & 255) + w1 * float(t.col[1] >> (8 * k) & 255) + w2 * float(t.col[2] >> (8 * k) & 255)) / 255;
                if ((t.flags & kAlphaTest) && s[3] < 0.5f) continue;
                const float alpha = blended ? std::clamp(s[3], 0.0f, 1.0f) : 1.0f;
                float* o = &rgba[(size_t(y) * W + size_t(x)) * 4];
                for (int k = 0; k < 3; ++k) {
                    const float lit = std::min(1.0f, s[size_t(k)] * t.shade);
                    // Straight alpha over what is there (the shadow has no colour: black).
                    o[k] = lit * alpha + o[k] * (1 - alpha);
                }
                o[3] = alpha + o[3] * (1 - alpha);
                if (!blended) dz = z;
            }
    };
    for (const Tri& t : tris)
        if (!(t.flags & kAlphaBlend)) draw(t, false);
    std::vector<const Tri*> glass;
    for (const Tri& t : tris)
        if (t.flags & kAlphaBlend) glass.push_back(&t);
    std::sort(glass.begin(), glass.end(), [](const Tri* a, const Tri* b) { return a->p[0].z + a->p[1].z + a->p[2].z < b->p[0].z + b->p[1].z + b->p[2].z; });
    for (const Tri* t : glass) draw(*t, true);

    // Averaged down: colour weighted by coverage.
    for (u32 y = 0; y < out_h; ++y)
        for (u32 x = 0; x < out_w; ++x) {
            float c[4] = {0, 0, 0, 0};
            for (u32 sy = 0; sy < kSs; ++sy)
                for (u32 sx = 0; sx < kSs; ++sx) {
                    const float* s = &rgba[(size_t(y * kSs + sy) * W + x * kSs + sx) * 4];
                    for (int k = 0; k < 3; ++k) c[k] += s[k] * s[3];
                    c[3] += s[3];
                }
            u32 px = 0;
            const float a = c[3] / float(kSs * kSs);
            for (int k = 0; k < 3; ++k) px |= u32(std::lround(std::clamp(c[3] > 0 ? c[k] / c[3] : 0.0f, 0.0f, 1.0f) * 255)) << (8 * k);
            px |= u32(std::lround(std::clamp(a, 0.0f, 1.0f) * 255)) << 24;
            out.rgba[size_t(y) * out_w + x] = px;
        }
    return out;
}

} // namespace gt4r::tool
