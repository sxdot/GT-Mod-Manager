// gtcarport list-courses <GT4 disc>, gt4-courses <GT4 disc> <GT3 disc> <out folder> <label>...: circuits of a Gran Turismo
// 4 disc as a mod of GT3 Revisited (its docs/MODDING.md "Adding courses"), each a genuine GT3 course file.
//
// GT4's course file descends from GT3's. Converted: the scenery, sky and backdrop models (MDLS to GTM1), the road with its
// walls, gates, grid and lookup grids (RNW4 to GTRW), the AI's lines, the replay cameras (REP4 to GTRC), the environment
// block; copied: the visibility lists, trackside billboards, lamp glows and the course map. A GT3 course lends the tire
// smoke. Left out: the road's reflections, cones, moving scenery (a still pose), night road lamps, the start's camera shots.

#include "carport.h"

#include "gt4r/disc/disc.h"
#include "gt4r/formats/course/ai_line.h"
#include "gt4r/formats/course/course_file.h"
#include "gt4r/formats/course/runway.h"
#include "gt4r/formats/db/specdb.h"
#include "gt4r/formats/model/mdls.h"
#include "gt4r/menu/text_table.h"

#include "base/config.h"
#include "base/file.h"
#include "disc/disc.h"
#include "formats/course/course_file.h"
#include "formats/course/road.h"
#include "video/ipu.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <functional>
#include <map>
#include <numbers>
#include <set>
#include <stdexcept>
#include <tuple>

namespace gt4r::tool {

namespace {

using course::Runway;
using course::Vec3;
using gt3r::s32;
using gt3r::u16;
using Reader = std::function<std::optional<Bytes>(const std::string&)>;

float rdf(ByteSpan d, size_t o) { u32 v = rd32(d, o); float f; std::memcpy(&f, &v, 4); return f; }

struct Out { // little-endian block writer
    Bytes b;
    void u16_(u32 v) { b.push_back(u8(v)), b.push_back(u8(v >> 8)); }
    void u32_(u32 v) { u16_(v & 0xFFFF), u16_(v >> 16); }
    void f(float v) { u32 x; std::memcpy(&x, &v, 4); u32_(x); }
    void at32(size_t o, u32 v) { for (int k = 0; k < 4; ++k) b[o + k] = u8(v >> (8 * k)); }
    void atf(size_t o, float v) { u32 x; std::memcpy(&x, &v, 4); at32(o, x); }
    void align(size_t n) { while (b.size() % n) b.push_back(0); }
    u32 here() const { return u32(b.size()); }
};

// GT3's 16 road surfaces from GT4's 24 (docs/specs/physics.md): 10 and 11 are hard, slightly rough
// edges (GT4 groups them with the curb, 1); 12 is a loose surface.
u32 material(u32 m) { return m == 10 || m == 11 ? 1 : m == 12 ? 5 : m; }

struct Gate { float x0, z0, x1, z1, dist, dx, dz, d; Vec3 mid; };

struct Surface {
    float y = 0;
    int tri = -1;
};
// The road's surfaces over each other at (x, z) (a course that crosses itself has two).
std::vector<Surface> surfaces(const Runway& r, float x, float z) {
    std::vector<Surface> out;
    for (size_t t = 0; t < r.triangles.size(); ++t) { // (Runway::height_at looks in one level only)
        const Vec3 &a = r.vertices[r.triangles[t].v[0]].pos, &b = r.vertices[r.triangles[t].v[1]].pos, &c = r.vertices[r.triangles[t].v[2]].pos;
        if (std::min({a.x, b.x, c.x}) > x || std::max({a.x, b.x, c.x}) < x || std::min({a.z, b.z, c.z}) > z || std::max({a.z, b.z, c.z}) < z) continue;
        const float d = (b.z - c.z) * (a.x - c.x) + (c.x - b.x) * (a.z - c.z);
        if (std::fabs(d) < 1e-9f) continue;
        const float l0 = ((b.z - c.z) * (x - c.x) + (c.x - b.x) * (z - c.z)) / d, l1 = ((c.z - a.z) * (x - c.x) + (a.x - c.x) * (z - c.z)) / d;
        if (l0 < -1e-3f || l1 < -1e-3f || l0 + l1 > 1.001f) continue;
        const float y = l0 * a.y + l1 * b.y + (1 - l0 - l1) * c.y;
        if (std::none_of(out.begin(), out.end(), [y](const Surface& s) { return std::fabs(s.y - y) < 1; })) out.push_back({y, int(t)});
    }
    return out;
}
Surface nearest_to(const std::vector<Surface>& s, float y) {
    return *std::min_element(s.begin(), s.end(), [y](const Surface& a, const Surface& b) { return std::fabs(a.y - y) < std::fabs(b.y - y); });
}
// The surface a closed line of places (x, z) runs on: where there are several, the one that goes on from the place before.
// tri -1 where there is none.
std::vector<Surface> follow(const Runway& r, const std::vector<Vec3>& line) {
    std::vector<std::vector<Surface>> all;
    for (const Vec3& p : line) all.push_back(surfaces(r, p.x, p.z));
    std::vector<Surface> out(line.size());
    size_t from = 0;
    while (from < all.size() && all[from].size() != 1) ++from;
    if (from == all.size()) from = 0;
    float y = all.empty() || all[from].empty() ? 0 : all[from][0].y;
    for (size_t i = 0; i < line.size(); ++i) {
        const size_t k = (from + i) % line.size();
        if (!all[k].empty()) out[k] = nearest_to(all[k], y), y = out[k].y;
        else out[k].y = y;
    }
    return out;
}

struct RoadOut {
    std::vector<Gate> gates;
    float length = 0;
    const Runway* r = nullptr;
    std::vector<int> tri_seg;
    // GT3's own test of a point between gate k and the next (0x227BA8).
    bool between(size_t k, float x, float z, float* dist = nullptr) const {
        const Gate &a = gates[k], &b = gates[(k + 1) % gates.size()];
        const float pa = a.dx * x + a.dz * z + a.d, pb = b.dx * x + b.dz * z + b.d;
        if (pa > 0 || pb < 0) return false;
        if ((b.x0 - a.x0) * (z - a.z0) - (b.z0 - a.z0) * (x - a.x0) < 0) return false;
        if ((b.x1 - a.x1) * (z - a.z1) - (b.z1 - a.z1) * (x - a.x1) > 0) return false;
        if (dist) { float db = b.dist < a.dist ? b.dist + length : b.dist; *dist = std::fmod(a.dist + (db - a.dist) * pa / (pa - pb), length); }
        return true;
    }
    // The road's height along each stretch's middle line, at kSteps + 1 places.
    static constexpr int kSteps = 24;
    std::vector<std::array<float, kSteps + 1>> heights;
    // Squared distance from the middle line of stretch k, height weighted up.
    float far(size_t k, Vec3 p) const {
        const Vec3 a = gates[k].mid, b = gates[(k + 1) % gates.size()].mid;
        const float dx = b.x - a.x, dz = b.z - a.z, l2 = dx * dx + dz * dz;
        const float t = l2 > 0 ? std::clamp(((p.x - a.x) * dx + (p.z - a.z) * dz) / l2, 0.f, 1.f) : 0;
        const bool in = between(k, p.x, p.z);
        const float ex = p.x - a.x - t * dx, ez = p.z - a.z - t * dz;
        const float ey = std::max(0.f, std::fabs(p.y - heights[k][size_t(std::lround(t * kSteps))]) - 3) * 8;
        return (ex * ex + ez * ez + ey * ey) * (in ? 0.25f : 1.f);
    }
    int nearest_flat(Vec3 p) const { // the gate whose middle is nearest, height aside
        auto d = [p](const Gate& g) { return std::hypot(g.mid.x - p.x, g.mid.z - p.z); };
        return int(std::min_element(gates.begin(), gates.end(), [&](const Gate& a, const Gate& b) { return d(a) < d(b); }) - gates.begin());
    }
    int nearest(Vec3 p) const {
        int best = 0; float bd = 1e30f;
        for (size_t k = 0; k < gates.size(); ++k) { float d = far(k, p); if (d < bd) bd = d, best = int(k); }
        return best;
    }
};

// The lookup grids: 8 m cells; per cell groups {n, segment, ids} in ascending segment order.
void write_grid(Out& o, float x0, float z0, int nx, int nz, const std::vector<std::map<u16, std::vector<u16>>>& cells) {
    const u32 at = o.here();
    o.u32_(0), o.u16_(u32(nx)), o.u16_(u32(nz));
    for (int i = 0; i < nx; ++i) o.f(x0 + 8.f * float(i));
    for (int i = 0; i < nz; ++i) o.f(z0 + 8.f * float(i));
    const u32 table = o.here();
    o.at32(at, table);
    o.b.resize(table + 4 * cells.size());
    const u32 none = o.here();
    o.u32_(0);
    for (size_t c = 0; c < cells.size(); ++c) {
        if (cells[c].empty()) { o.at32(table + 4 * c, none); continue; }
        o.at32(table + 4 * c, o.here());
        for (auto& [seg, ids] : cells[c]) { o.u16_(u32(ids.size())), o.u16_(seg); for (u16 i : ids) o.u16_(i); }
        o.u16_(0);
    }
    o.align(16);
}

Bytes make_road(const Runway& r, RoadOut& ro) {
    ro.r = &r, ro.length = r.length;
    // Gate heights are not the road's.
    std::vector<Vec3> middles;
    for (auto& c : r.checkpoints) middles.push_back(c.middle);
    const std::vector<Surface> under = follow(r, middles);
    for (auto& c : r.checkpoints) {
        Gate g{c.left.x, c.left.z, c.right.x, c.right.z, c.v, 0, 0, 0, c.middle};
        const float rx = g.x1 - g.x0, rz = g.z1 - g.z0, l = std::hypot(rx, rz);
        g.dx = -rz / l, g.dz = rx / l; // against the travel: travel = right x up ... checked below
        g.mid.y = under[ro.gates.size()].y;
        ro.gates.push_back(g);
    }
    { // the direction's sign from the gates' own order
        int against = 0;
        for (size_t k = 0; k + 1 < ro.gates.size(); ++k) {
            auto &a = ro.gates[k], &b = ro.gates[k + 1];
            against += (b.mid.x - a.mid.x) * a.dx + (b.mid.z - a.mid.z) * a.dz < 0 ? 1 : -1;
        }
        for (auto& g : ro.gates) { if (against < 0) g.dx = -g.dx, g.dz = -g.dz; g.d = -(g.dx * g.x0 + g.dz * g.z0); }
    }
    const size_t nseg = ro.gates.size();
    for (size_t k = 0; k < nseg; ++k) {
        const Vec3 a = ro.gates[k].mid, b = ro.gates[(k + 1) % nseg].mid;
        auto& h = ro.heights.emplace_back();
        float y = a.y;
        for (int i = 0; i <= RoadOut::kSteps; ++i) {
            const float t = float(i) / RoadOut::kSteps, straight = a.y + t * (b.y - a.y);
            const std::vector<Surface> on = surfaces(r, a.x + t * (b.x - a.x), a.z + t * (b.z - a.z));
            // (A step of more than 4 m leaves the road for another level.)
            if (!on.empty() && std::fabs(nearest_to(on, y).y - y) < 4) y = nearest_to(on, y).y;
            else if (on.empty()) y = straight;
            h[size_t(i)] = y;
        }
    }
    // Triangles by stretch between two gates.
    std::vector<std::vector<u32>> seg_tris(nseg);
    std::vector<std::set<u16>> ids(nseg), neigh(nseg);
    for (u32 t = 0; t < r.triangles.size(); ++t) {
        Vec3 c{};
        for (u16 v : r.triangles[t].v) c.x += r.vertices[v].pos.x / 3, c.y += r.vertices[v].pos.y / 3, c.z += r.vertices[v].pos.z / 3;
        const int s = ro.nearest(c);
        ro.tri_seg.push_back(s);
        seg_tris[size_t(s)].push_back(t);
        for (int k = -3; k <= 3; ++k) {
            const size_t q = size_t((s + k + int(nseg)) % int(nseg));
            bool in = ro.between(q, c.x, c.z);
            for (u16 v : r.triangles[t].v) in |= ro.between(q, r.vertices[v].pos.x, r.vertices[v].pos.z);
            if (in) ids[size_t(s)].insert(u16(q));
        }
    }
    // Neighbors: the stretches before and after, then any sharing a vertex or touching at the same height.
    std::map<std::tuple<int, int, int>, std::set<u16>> at;
    auto key = [](Vec3 p) { return std::tuple{int(std::lround(p.x * 50)), int(std::lround(p.y * 50)), int(std::lround(p.z * 50))}; };
    for (u32 t = 0; t < r.triangles.size(); ++t) for (u16 v : r.triangles[t].v) at[key(r.vertices[v].pos)].insert(u16(ro.tri_seg[t]));
    auto link = [&](int a, int b) { if (a != b) neigh[size_t(a)].insert(u16(b)), neigh[size_t(b)].insert(u16(a)); };
    for (auto& [k, s] : at) for (u16 a : s) for (u16 b : s) link(a, b);

    // Cells.
    const float x0 = std::floor(r.min.x / 8) * 8 - 16, z0 = std::floor(r.min.z / 8) * 8 - 16;
    const int nx = int((r.max.x - x0) / 8) + 4, nz = int((r.max.z - z0) / 8) + 4;
    auto cell = [&](float x, float z) { return size_t(int((z - z0) / 8) * (nx - 1) + int((x - x0) / 8)); };
    std::vector<std::map<u16, std::vector<u16>>> tri_cells(size_t(nx - 1) * size_t(nz - 1)), wall_cells(tri_cells.size());
    std::vector<std::vector<u32>> flat(tri_cells.size());
    for (size_t s = 0; s < nseg; ++s)
        for (size_t i = 0; i < seg_tris[s].size(); ++i) {
            float lx = 1e30f, lz = 1e30f, hx = -1e30f, hz = -1e30f;
            for (u16 v : r.triangles[seg_tris[s][i]].v) {
                auto& p = r.vertices[v].pos;
                lx = std::min(lx, p.x), hx = std::max(hx, p.x), lz = std::min(lz, p.z), hz = std::max(hz, p.z);
            }
            for (int iz = int((lz - 0.01f - z0) / 8); iz <= int((hz + 0.01f - z0) / 8); ++iz)
                for (int ix = int((lx - 0.01f - x0) / 8); ix <= int((hx + 0.01f - x0) / 8); ++ix)
                    tri_cells[size_t(iz * (nx - 1) + ix)][u16(s)].push_back(u16(i)), flat[size_t(iz * (nx - 1) + ix)].push_back(seg_tris[s][i]);
        }
    auto road_near = [&](Vec3 p, float reach, float* height) { // the segment whose surface is at p (xz), nearest in height
        int best = -1; float bd = reach;
        for (u32 t : flat[cell(p.x, p.z)]) {
            auto &a = r.vertices[r.triangles[t].v[0]].pos, &b = r.vertices[r.triangles[t].v[1]].pos, &c = r.vertices[r.triangles[t].v[2]].pos;
            const float d = (b.z - c.z) * (a.x - c.x) + (c.x - b.x) * (a.z - c.z);
            if (std::fabs(d) < 1e-9f) continue;
            const float l0 = ((b.z - c.z) * (p.x - c.x) + (c.x - b.x) * (p.z - c.z)) / d, l1 = ((c.z - a.z) * (p.x - c.x) + (a.x - c.x) * (p.z - c.z)) / d;
            if (l0 < -1e-3f || l1 < -1e-3f || l0 + l1 > 1.001f) continue;
            const float y = l0 * a.y + l1 * b.y + (1 - l0 - l1) * c.y, e = std::fabs(y - p.y);
            if (e < bd) { bd = e, best = ro.tri_seg[t]; if (height) *height = y; }
        }
        return best;
    };
    for (u32 t = 0; t < r.triangles.size(); ++t)
        for (u16 v : r.triangles[t].v) { // T-junctions
            const int s = road_near(r.vertices[v].pos, 0.3f, nullptr);
            if (s >= 0) link(ro.tri_seg[t], s);
        }

    // Walls: the collision step looks for the points within 8 m of a car, so long edges are cut (GT3's are under 8 m).
    struct W { Vec3 p; u32 flags; };
    std::vector<std::vector<W>> loops;
    for (size_t i = 0; i < r.wall_vertices.size();) {
        u32 n = r.wall_vertices[i].tag & 0xFFFF;
        if (!n || i + n > r.wall_vertices.size()) throw std::runtime_error("wall chain");
        std::vector<W> l;
        for (u32 k = 0; k < n; ++k) {
            auto &a = r.wall_vertices[i + k], &b = r.wall_vertices[i + (k + 1) % n];
            const u32 fl = a.tag >> 16;
            // The last vertex's tag is a negative s16 stored with its flags apart.
            l.push_back({a.pos, fl});
            const float len = std::hypot(b.pos.x - a.pos.x, b.pos.z - a.pos.z);
            const int cut = int(std::ceil(len / 7.5f));
            for (int c = 1; c < cut; ++c) {
                const float t = float(c) / float(cut);
                l.push_back({{a.pos.x + t * (b.pos.x - a.pos.x), a.pos.y + t * (b.pos.y - a.pos.y), a.pos.z + t * (b.pos.z - a.pos.z)}, fl & 2});
            }
        }
        loops.push_back(std::move(l));
        i += n;
    }

    Out o;
    o.b.resize(0x60);
    std::memcpy(o.b.data(), "GTRW", 4);
    o.at32(0x10, 9), o.at32(0x14, 0x47543452), o.atf(0x18, r.length), o.atf(0x1C, 0);
    // Markers: the start line, three sector lines (group 0), 19 logger marks (group 1).
    std::vector<std::tuple<float, u32, u32>> marks{{0.f, 0, 0xFFFF}, {0.02f, 1, 0xFFFF}};
    for (int k = 1; k < 4; ++k) marks.push_back({r.length * float(k) / 4, 2, 0});
    for (int k = 1; k < 20; ++k) marks.push_back({r.length * (float(k) - 0.5f) / 20, 2, 1});
    std::sort(marks.begin(), marks.end());
    o.at32(0x20, 1u | u32(marks.size()) << 16), o.at32(0x24, o.here());
    for (auto& [d, a, b] : marks) o.u16_(a), o.u16_(b), o.f(d);
    o.align(16);
    // Grid: the race start reads eight places; the ones past GT4's are laid out behind the last row.
    std::vector<Runway::Place> grid(r.grid.begin(), r.grid.end());
    const size_t real = std::min<size_t>(grid.size(), 8);
    grid.resize(real);
    while (grid.size() < 8 && grid.size() >= 4) {
        auto a = grid[grid.size() - 2], b = grid[grid.size() - 4];
        a.pos = {2 * a.pos.x - b.pos.x, a.pos.y, 2 * a.pos.z - b.pos.z};
        grid.push_back(a);
    }
    o.at32(0x28, u32(real)), o.at32(0x2C, o.here());
    for (auto& g : grid) {
        float y = g.pos.y;
        road_near(g.pos, 60, &y);
        o.f(g.pos.x), o.f(y), o.f(g.pos.z), o.f(g.heading);
    }
    o.b.resize(o.b.size() + 0x40); // zeros: what a car off the road reads as its neighbor list
    const u32 segs = o.here();
    o.at32(0x30, u32(nseg)), o.at32(0x34, segs);
    o.b.resize(segs + 0x40 * nseg);
    for (size_t s = 0; s < nseg; ++s) {
        std::map<u16, u16> vi;
        std::vector<u16> vs;
        for (u32 t : seg_tris[s]) for (u16 v : r.triangles[t].v) if (vi.emplace(v, u16(vs.size())).second) vs.push_back(v);
        const u32 voff = o.here();
        for (u16 v : vs) {
            auto& q = r.vertices[v];
            o.f(q.pos.x), o.f(q.pos.y), o.f(q.pos.z);
            o.u16_(u32(q.b) * 257), o.u16_(u32((q.c & 0x7F) * 65535 / 127)); // sun, sky
        }
        const u32 toff = o.here();
        for (u32 t : seg_tris[s]) {
            auto& q = r.triangles[t];
            for (u16 v : q.v) o.u16_(vi[v]);
            o.u16_(0), o.u32_(material(q.bits & 0x1F)), o.u32_(q.kind & 3);
        }
        const u32 coff = o.here();
        ids[s].insert(u16(s));
        o.u16_(u32(s));
        for (u16 k : ids[s]) if (k != s) o.u16_(k);
        o.align(16);
        const u16 prev = u16((s + nseg - 1) % nseg), next = u16((s + 1) % nseg);
        std::vector<u16> nb{prev, next};
        for (u16 k : neigh[s]) if (k != prev && k != next) nb.push_back(k);
        if (nb.size() > 20) nb.resize(20);
        const size_t q = segs + 0x40 * s;
        o.at32(q, u32(vs.size()) | u32(seg_tris[s].size()) << 16), o.at32(q + 4, voff), o.at32(q + 8, toff), o.at32(q + 0x10, coff);
        o.at32(q + 0x14, u32(ids[s].size()) | u32(nb.size()) << 16);
        for (size_t k = 0; k < nb.size(); ++k) o.b[q + 0x18 + 2 * k] = u8(nb[k]), o.b[q + 0x19 + 2 * k] = u8(nb[k] >> 8);
    }
    const u32 walls = o.here();
    u32 nw = 0;
    for (auto& l : loops) {
        if (l.size() > 32767) throw std::runtime_error("wall loop too long");
        for (size_t k = 0; k < l.size(); ++k) {
            o.f(l[k].p.x), o.f(l[k].p.y), o.f(l[k].p.z);
            o.u16_(k == 0 ? u32(l.size()) : k + 1 == l.size() ? u32(-s32(l.size())) & 0xFFFF : 0), o.u16_(l[k].flags);
            // The road segment it bounds: the surface at it or a little to its left (the drivable side).
            const W& b = l[(k + 1) % l.size()];
            const float ex = b.p.x - l[k].p.x, ez = b.p.z - l[k].p.z, n = std::max(1e-3f, std::hypot(ex, ez));
            int s = -1;
            for (float m : {0.3f, 1.f, 2.5f, 0.f})
                if (s < 0) {
                    Vec3 q{l[k].p.x + ez / n * m, l[k].p.y, l[k].p.z - ex / n * m};
                    if (q.x > x0 && q.z > z0 && q.x < x0 + 8.f * float(nx - 2) && q.z < z0 + 8.f * float(nz - 2)) s = road_near(q, 12, nullptr);
                }
            if (s < 0) s = ro.nearest(l[k].p);
            const size_t c = cell(std::clamp(l[k].p.x, x0, x0 + 8.f * float(nx - 2)), std::clamp(l[k].p.z, z0, z0 + 8.f * float(nz - 2)));
            wall_cells[c][u16(s)].push_back(u16(nw++));
        }
    }
    if (nw > 65535) throw std::runtime_error("too many wall points");
    o.at32(0x38, nw), o.at32(0x3C, walls);
    o.at32(0x40, u32(nseg)), o.at32(0x44, o.here());
    for (auto& g : ro.gates) for (float v : {g.x0, g.z0, g.x1, g.z1, g.dist, g.dx, g.dz, g.d}) o.f(v);
    o.at32(0x48, o.here()), write_grid(o, x0, z0, nx, nz, tri_cells);
    o.at32(0x4C, o.here()), write_grid(o, x0, z0, nx, nz, wall_cells);
    o.at32(0x50, 0), o.at32(0x54, o.here()), o.at32(0x58, 0), o.at32(0x5C, o.here());
    o.align(16), o.at32(0x0C, o.here());
    return o.b;
}

Bytes make_lines(const course::AiData& ai, const RoadOut& ro) {
    Out o;
    o.b.resize(0x48);
    o.at32(4, 8);
    std::memcpy(o.b.data() + 0x28, "from a GT4 course\n", 18);
    for (int li = 1; li < 8; ++li) { // the race's line k is the file's k - 1
        if (li == 5) continue;       // GT3's side map; GT4 keeps something else there
        auto line = ai.lines[size_t(li)];
        std::erase_if(line, [](auto& p) { return p.speed_adjust == -128; });
        if (line.empty()) continue;
        o.at32(0x08 + 4 * size_t(li), o.here());
        o.u32_(u32(line.size()));
        auto fix = [](float v) { return u32(s32(std::lround(double(v) * 4096))); };
        // A point's stretch; where the course crosses itself, the one soonest after the point before.
        std::vector<std::vector<int>> on;
        for (auto& p : line) {
            const Vec3 q{-p.x, 0, p.y};
            std::vector<int> segs;
            for (const Surface& u : surfaces(*ro.r, q.x, q.z)) segs.push_back(ro.tri_seg[size_t(u.tri)]);
            if (segs.empty()) segs.push_back(ro.nearest({q.x, ro.gates[size_t(ro.nearest_flat(q))].mid.y, q.z}));
            on.push_back(std::move(segs));
        }
        size_t first = 0;
        while (first < on.size() && on[first].size() != 1) ++first;
        if (first == on.size()) first = 0;
        for (size_t i = 1; i < on.size(); ++i) {
            const float from = ro.gates[size_t(on[(first + i - 1) % on.size()][0])].dist;
            std::vector<int>& segs = on[(first + i) % on.size()];
            auto ahead = [&](int k) { return std::fmod(ro.gates[size_t(k)].dist - from + 50 + 2 * ro.length, ro.length); };
            std::iter_swap(segs.begin(), std::min_element(segs.begin(), segs.end(), [&](int x, int y) { return ahead(x) < ahead(y); }));
        }
        for (size_t k = 0; k < line.size(); ++k) {
            const auto& p = line[k];
            const int seg = on[k][0];
            o.u32_(u32(p.kind) | u32(u8(p.brake_adjust)) << 8 | u32(u8(p.speed_adjust)) << 16);
            o.u32_(fix(p.x)), o.u32_(fix(p.y)), o.u32_(0), o.u32_(u32(seg)), o.u32_(0), o.u32_(fix(p.radius)), o.u32_(0), o.u32_(0);
            // A signed heading in 1/4096 turn (the loader converts the whole word).
            double h = std::remainder(double(p.heading), 2 * std::numbers::pi);
            o.u32_(u32(s32(std::lround(h * 4096 / (2 * std::numbers::pi)))));
        }
    }
    o.at32(0, o.here());
    return o.b;
}

// REP4 replay cameras as GTRC: the lens is a zoom (1 / tan of half the angle) instead of an angle.
Bytes make_cameras(ByteSpan d, float length) {
    if (d.size() < 0x40 || std::memcmp(d.data(), "REP4", 4)) return {};
    const u32 n = std::min<u32>(rd32(d, 0x20), 1024), recs = rd32(d, 0x24);
    auto zoom = [](float deg) { return 1 / std::tan(std::clamp(deg, 0.5f, 150.f) * float(std::numbers::pi) / 360); };
    Out o;
    o.b.resize(0x40);
    std::memcpy(o.b.data(), "GTRC", 4);
    o.at32(0x14, 0x47543452), o.atf(0x18, length), o.atf(0x1C, rdf(d, 0x18)), o.at32(0x24, n), o.at32(0x28, 0x40);
    o.b.resize(0x40 + 0x80 * size_t(n));
    for (u32 i = 0; i < n; ++i) {
        const size_t s = recs + 0x7C * size_t(i), q = 0x40 + 0x80 * size_t(i);
        const u32 kind = rd32(d, s);
        const bool width = kind & 0x100;
        auto curve = [&](size_t from, size_t to, int lens) {
            const u32 off = rd32(d, s + from);
            if (!off) return;
            o.at32(q + to, o.here());
            const u32 c = rd32(d, off);
            o.u32_(c);
            for (u32 k = 0; k < c; ++k) {
                const float v = rdf(d, off + 8 + 8 * k);
                o.f(rdf(d, off + 4 + 8 * k)), o.f(!lens ? v : width ? 2 / std::max(v, 0.1f) : zoom(v));
            }
        };
        o.at32(q, (kind & 0xF) | (width ? 0x10 : 0));
        o.atf(q + 4, rdf(d, s + 4)), o.atf(q + 8, rdf(d, s + 8));
        o.atf(q + 0x1C, rdf(d, s + 0x0C)), o.atf(q + 0x64, rdf(d, s + 0x18));
        o.atf(q + 0x28, zoom(rdf(d, s + 0x60))), o.atf(q + 0x2C, zoom(rdf(d, s + 0x5C)));
        curve(0x4C, 0x34, 1);
        for (size_t k = 0; k < 3; ++k) curve(0x34 + 4 * k, 0x40 + 4 * k, 0), curve(0x40 + 4 * k, 0x58 + 4 * k, 0);
    }
    o.align(16);
    return o.b;
}

struct FlyingStart { // where a free run or time trial starts: metres before the line, km/h (0: the game's own)
    int metres = 0, kmh = 0;
};

// The course file of GT3 for GT4's `src` and its drivers' file `ad`; throws when it cannot be made.
Bytes convert(const Bytes& src, const Bytes& ad, const Bytes& donor, FlyingStart fly) {
    const course::CourseFile f = course::CourseFile::parse(src);
    const auto df = gt3r::course::CourseFile::parse(donor);
    std::map<int, Bytes> out;
    auto keep = [&out](int slot, ByteSpan s) { if (!s.empty()) out[slot] = Bytes(s.begin(), s.end()); };
    const ByteSpan env = f.section(src, 32), donor_env = df.section(donor, 32);
    if (env.size() < 0x1380 || donor_env.size() < 0x920) throw std::runtime_error("no environment block");
    // GT4 doubles the finished picture; GT3 does not, so the stored colours are doubled here.
    for (int slot : {1, 5, 21, 22, 23, 24}) {
        const ByteSpan s = f.section(src, slot);
        if (!mdls::is_mdls(s)) continue;
        mdls::Scene sc;
        sc.color_scale = course::scenery_color_scale(env);
        out[slot] = mdls::to_gtm1(s, nullptr, sc);
    }
    for (int slot : {2, 3, 4, 6, 7, 29, 30, 33, 35}) keep(slot, f.section(src, slot));
    // GT3's fields sit at the same offsets; the smoke's settings go with the donor's smoke picture.
    out[32] = Bytes(env.begin(), env.begin() + 0x1380);
    std::memcpy(out[32].data() + 0x4D0, donor_env.data() + 0x4D0, 0x450);
    keep(26, df.section(donor, 26));
    const Runway r = Runway::parse(f.section(src, course::kSlotRunway));
    RoadOut ro;
    out[28] = make_road(r, ro);
    const course::AiData ai = course::AiData::parse(ad);
    out[31] = make_lines(ai, ro);
    if (Bytes c = make_cameras(f.section(src, 44), r.length); !c.empty()) out[34] = c;
    for (int k = 0; k < 4; ++k)
        if (ai.sets[size_t(k)]) {
            Bytes s(ai.sets[size_t(k)]->begin(), ai.sets[size_t(k)]->begin() + 25); // past 24 the games differ
            s.resize(0x40);
            s[25] = u8(fly.metres / 10), s[26] = u8(fly.kmh / 5);
            out[37 + k] = s;
        }
    Out o;
    o.b.resize(48 * 4);
    for (auto& [slot, b] : out) {
        if (slot != 1) o.align(128);
        o.at32(4 * size_t(slot), o.here());
        o.b.insert(o.b.end(), b.begin(), b.end());
    }
    o.align(128);
    const auto check = gt3r::course::CourseFile::parse(o.b);
    const auto road = gt3r::course::Road::parse(check.section(o.b, 28));
    if (road.grid_index.empty() || road.wall_grid.empty()) throw std::runtime_error("the road's lookup grids do not read back");
    return o.b;
}

// Latin letters without their accents (GT3 Revisited's menus show no others), file syntax as '-'.
std::string plain(const std::string& s) {
    static const std::pair<const char*, const char*> kLetters[] = {
        {"à", "a"}, {"á", "a"}, {"â", "a"}, {"ä", "a"}, {"ç", "c"}, {"è", "e"}, {"é", "e"}, {"ê", "e"}, {"ë", "e"}, {"í", "i"}, {"î", "i"},
        {"ñ", "n"}, {"ó", "o"}, {"ô", "o"}, {"ö", "o"}, {"ú", "u"}, {"ù", "u"}, {"û", "u"}, {"ü", "u"}, {"ß", "ss"}, {"É", "E"}, {"Ö", "O"}, {"Ü", "U"}, {"’", "'"}};
    std::string out = s;
    for (const auto& [from, to] : kLetters)
        for (size_t at; (at = out.find(from)) != std::string::npos;) out.replace(at, std::strlen(from), to);
    for (char& c : out)
        if (c == '=' || c == ';' || c == '[' || c == ']' || c == '#' || u8(c) < 0x20) c = '-';
    return out;
}
bool ascii(const std::string& s) {
    return !s.empty() && std::all_of(s.begin(), s.end(), [](char c) { return u8(c) < 0x80; });
}

struct Circuit {
    std::string label, name;
    int surface = 0; // COURSE +0x10: 0 dry, 1 wet, 2 dirt, 3 snow
};

// A circuit to race on: not a photo location, the gymkhana pads, a drag strip, a licence test's part of the test course, or
// the second file of Sarthe for its 24 hours.
bool circuit(const std::string& l) {
    for (const char* p : {"ss_", "gymkhana", "testcourse_"})
        if (l.rfind(p, 0) == 0) return false;
    return l != "fisco_slalom" && l != "lasvegas" && l != "sarthe24" && l != "sarthe_old24";
}

std::vector<Circuit> circuits(gt4r::Disc& disc, const Reader& read) {
    gt3r::Volume* vol = &disc.volume();
    db::SpecDb sdb(read, [vol](const std::string& dir) { return vol->list_dir(dir); }, "american");
    // The menus' names, in English where the disc has it.
    menu::TextTable text;
    for (const char* lang : {"US", "UK", "GB", "EN"}) {
        if (text.page("CourseName")) break;
        for (const std::string& path : {std::string("rtext/") + lang + ".rt2", std::string("projects/gtmode/") + lang + "/rtext.rt2"})
            if (const std::optional<Bytes> f = read(path); f && menu::TextTable::is_table(*f)) text.merge(menu::TextTable::parse(*f));
    }
    std::vector<Circuit> out;
    const db::Table* table = sdb.table("COURSE");
    for (const db::CourseEntry& c : sdb.courses()) {
        if (!circuit(c.label) || !read("crs/" + c.label + ".ad")) continue;
        Circuit x;
        x.label = c.label;
        if (const std::string* n = text.find("CourseName", c.label)) x.name = plain(*n);
        if (!ascii(x.name)) x.name = plain(c.name);
        if (!ascii(x.name)) x.name = c.label;
        if (table)
            if (const ByteSpan row = table->row(c.id); row.size() > 0x10) x.surface = row[0x10];
        out.push_back(std::move(x));
    }
    std::sort(out.begin(), out.end(), [](const Circuit& a, const Circuit& b) { return a.name < b.name; });
    return out;
}

// The part x, y, w, h of a picture.
Picture cut(const Picture& p, u32 x, u32 y, u32 w, u32 h) {
    Picture out{w, h, std::vector<u32>(size_t(w) * h)};
    for (u32 j = 0; j < h; ++j)
        for (u32 i = 0; i < w; ++i) out.rgba[size_t(j) * w + i] = p.rgba[size_t(y + j) * p.w + x + i];
    return out;
}
// Without its clear border.
Picture trim(const Picture& p) {
    u32 x0 = p.w, y0 = p.h, x1 = 0, y1 = 0;
    for (u32 y = 0; y < p.h; ++y)
        for (u32 x = 0; x < p.w; ++x)
            if (p.rgba[size_t(y) * p.w + x] >> 24 > 8) x0 = std::min(x0, x), x1 = std::max(x1, x + 1), y0 = std::min(y0, y), y1 = std::max(y1, y + 1);
    return x1 > x0 && y1 > y0 ? cut(p, x0, y0, x1 - x0, y1 - y0) : p;
}

// GT3's course tile is a panel at 2, 12 of 55 x 42, 52 x 29; here four times that, the logo on white.
Picture tile(const Picture& logo) {
    Picture panel{208, 116, std::vector<u32>(208 * 116, 0xFFFFFFFFu)};
    const Picture in = fit(logo, 196, 104, 0xFFFFFFFFu);
    for (u32 y = 0; y < in.h; ++y) std::copy_n(in.rgba.begin() + y * in.w, in.w, panel.rgba.begin() + (y + 6) * panel.w + 6);
    Picture out{220, 168, std::vector<u32>(220 * 168, 0)};
    for (u32 y = 0; y < panel.h; ++y) std::copy_n(panel.rgba.begin() + y * panel.w, panel.w, out.rgba.begin() + (y + 48) * out.w + 8);
    return out;
}

// The still GT4 shows before a course's film (mpeg/main/course.ipic): its middle, inside the film's frame.
std::optional<Picture> still(const Bytes& ipic, const std::string& name) {
    try {
        for (const gt3r::video::IpuArchiveEntry& e : gt3r::video::parse_ipua(ipic)) {
            if (e.name != name || size_t(e.offset) + e.size > ipic.size()) continue;
            const gt3r::video::Frame f = gt3r::video::decode_ipum(ByteSpan(ipic.data() + e.offset, e.size));
            if (f.width != 640 || f.height != 448) return std::nullopt;
            Picture p{640, 448, std::vector<u32>(640 * 448)};
            for (int y = 0; y < f.height; ++y)
                for (int x = 0; x < f.width; ++x) {
                    const size_t c = size_t(y / 2) * size_t(f.chroma_width()) + size_t(x / 2);
                    const float l = 1.164f * (float(f.y[size_t(y) * size_t(f.width) + size_t(x)]) - 16), u = float(f.u[c]) - 128, v = float(f.v[c]) - 128;
                    auto b = [](float k) { return u32(std::clamp(k + 0.5f, 0.0f, 255.0f)); };
                    p.rgba[size_t(y) * 640 + size_t(x)] = b(l + 1.596f * v) | b(l - 0.813f * v - 0.391f * u) << 8 | b(l + 2.018f * u) << 16 | 0xFF000000u;
                }
            return cut(p, 144, 78, 352, 246); // (640 x 448 shows as 4:3)
        }
    } catch (const std::exception&) {
    }
    return std::nullopt;
}

Reader reader(gt3r::Volume& vol) {
    return [&vol](const std::string& path) -> std::optional<Bytes> {
        const gt3r::Volume::Entry* e = vol.find(path);
        return e ? std::optional<Bytes>(vol.read(*e)) : std::nullopt;
    };
}

} // namespace

int list_gt4_courses(const std::string& gt4_disc) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(gt4_disc);
    static const char* const kSurface[] = {"", "Wet", "Dirt", "Snow"};
    std::printf("#disc\t%s\t%s\n", disc->info().serial.c_str(), disc->info().description.c_str());
    for (const Circuit& c : circuits(*disc, reader(disc->volume())))
        std::printf("%s\t%s\t%s\t\n", c.label.c_str(), c.name.c_str(), c.surface > 0 && c.surface < 4 ? kSurface[c.surface] : "");
    return 0;
}

int gt4_courses(const std::string& gt4_disc, const std::string& gt3_disc, const std::string& out, const std::vector<std::string>& labels) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(gt4_disc);
    const std::unique_ptr<gt3r::Disc> disc3 = gt3r::Disc::open(gt3_disc);
    const Reader read = reader(disc->volume()), read3 = reader(disc3->volume());
    std::map<bool, Bytes> donors; // by loose surface
    for (const bool loose : {false, true})
        for (const char* dir : {"courses/US/", "courses/", "courses/EU/", "courses/UK/", "courses/JP/"})
            if (std::optional<Bytes> d = read3(std::string(dir) + (loose ? "smtsouth" : "trialmt")); d && donors[loose].empty()) donors[loose] = std::move(*d);
    if (donors[false].empty() || donors[true].empty()) throw std::runtime_error("the Gran Turismo 3 disc has no Trial Mountain or Smokey Mountain");
    const std::optional<Bytes> ipic = read("mpeg/main/course.ipic");

    const std::vector<Circuit> all = circuits(*disc, read);
    const bool every = labels.size() == 1 && labels[0] == "all";
    for (const char* d : {"", "/courses", "/files", "/files/courses", "/files/courses/US", "/images"}) gt3r::host_make_dir(out + d);
    int done = 0, failed = 0;
    for (const std::string& l : labels)
        if (!every && std::none_of(all.begin(), all.end(), [&](const Circuit& c) { return c.label == l; }))
            std::printf("  %s: not a circuit of this disc\n", l.c_str()), ++failed;
    for (const Circuit& c : all) {
        if (!every && std::find(labels.begin(), labels.end(), c.label) == labels.end()) continue;
        const std::string id = "gt4_" + c.label;
        try {
            const std::optional<Bytes> src = read("crs/" + c.label), ad = read("crs/" + c.label + ".ad");
            if (!src || !ad) throw std::runtime_error("not on the disc");
            // The Nordschleife's own start is too close to the last chicane at speed.
            const Bytes file = convert(*src, *ad, donors[c.surface >= 2], c.label == "nurburgring" ? FlyingStart{100, 80} : FlyingStart{});
            if (!gt3r::write_host_file(out + "/files/courses/US/" + id, file)) throw std::runtime_error("the course file could not be written");
            gt3r::IniDocument ini;
            ini.set("course", "name", c.name);
            ini.set("course", "surface", c.surface >= 2 ? "dirt" : "tarmac");
            // Pictures, a reversed or wet course's from the course itself.
            const std::string base = c.label.rfind("r_", 0) == 0 ? c.label.substr(2) : c.label;
            auto piece = [&](const char* kind) -> std::optional<Picture> {
                for (const std::string& n : {c.label, base})
                    if (std::optional<Picture> p = tex1_picture(read(std::string("piece/") + kind + "/" + n + ".img"))) return trim(*p);
                return std::nullopt;
            };
            auto put = [&](const char* key, const std::optional<Picture>& p) {
                const std::string path = "images/" + id + "_" + key + ".png";
                if (p && write_png(out + "/" + path, *p)) ini.set("course", key, path);
            };
            const std::optional<Picture> logo = piece("crs_logo");
            put("icon", logo ? std::optional<Picture>(tile(*logo)) : std::nullopt);
            put("logo", logo);
            put("map", piece("crs_map"));
            if (ipic) {
                std::optional<Picture> s = still(*ipic, c.label);
                put("picture", s ? s : still(*ipic, base));
            }
            if (!ini.save(out + "/courses/" + id + ".ini")) throw std::runtime_error("its definition could not be written");
            ++done;
            std::printf("  %s\n", c.name.c_str());
        } catch (const std::exception& e) {
            std::printf("  %s: not converted (%s)\n", c.name.c_str(), e.what());
            ++failed;
        }
    }
    if (done) {
        gt3r::IniDocument m;
        m.set("mod", "name", "Gran Turismo 4 courses");
        m.set("mod", "version", "1");
        m.set("mod", "author", "converted by GT Mod Manager");
        m.set("mod", "description", "Courses of your Gran Turismo 4 disc, converted by GT Mod Manager. They hold that disc's data: for your own use.");
        m.save(out + "/mod.ini");
    }
    std::printf("%d courses converted, %d not\n", done, failed);
    return done ? 0 : 1;
}

} // namespace gt4r::tool
