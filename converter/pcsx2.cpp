// PCSX2 texture packs as Revisited mods, converted with the player's disc: the same conversion as GT4 Revisited's
// `gt4tool pcsx2-pack` and GT3 Revisited's `gt3tool tex-pcsx2` (their engines' own functions), in the converter GT Mod
// Manager bundles, so a phone (where an app runs no programs of its own) converts packs too.
#include "carport.h"

#include "base/file.h"
#include "formats/pcsx2_textures.h"
#include "formats/texture_pack.h"
#include "disc/disc.h"
#include "gt4r/disc/disc.h"
#include "gt4r/settings/pcsx2_pack.h"
#include "gt4r/settings/texture_files.h"

#include <cstdio>
#include <optional>
#include <string>
#include <vector>

namespace gt4r::tool {

// gt4tool pcsx2-pack <disc> <pack folder> <mod dir>
int pcsx2_gt4(const std::string& disc_path, const std::string& picked, const std::string& mod) {
    const std::unique_ptr<gt4r::Disc> disc = gt4r::Disc::open(disc_path);
    const std::string pack = settings::pcsx2_pack_folder(picked, disc->info().key);
    if (pack.empty()) {
        std::printf("%s: no replacements folder (in it, or in its %s folder)\n", picked.c_str(), disc->info().key.c_str());
        return 1;
    }
    const settings::FileReader read = [&disc](const std::string& path) -> std::optional<Bytes> {
        if (const auto* e = disc->volume().find(path)) return disc->volume().read(*e);
        return std::nullopt;
    };
    std::vector<std::string> paths;
    for (const ImageFile& f : disc->files())
        if (settings::has_pack_textures(f.path)) paths.push_back(f.path);
    const settings::Pcsx2Conversion r =
        settings::convert_pcsx2_pack(paths, read, pack, mod, "PCSX2 texture pack (" + pack.substr(pack.find_last_of("/\\") + 1) + ")");
    std::printf("%s\n", r.message.c_str());
    return r.ok ? 0 : 1;
}

// gt3tool tex-pcsx2 <disc> <pack folder> <mod dir>
int pcsx2_gt3(const std::string& disc_path, const std::string& pack, const std::string& mod) {
    namespace tp = gt3r::texture_pack;
    const std::unique_ptr<gt3r::Disc> disc = gt3r::Disc::open(disc_path);
    gt3r::Volume& vol = disc->volume();
    tp::Pcsx2Index index;
    for (const gt3r::Volume::Entry& e : vol.entries()) {
        if (!tp::dump_reads(e.path) || e.size == 0) continue;
        try {
            index.add_file(e.path, vol.read(e));
        } catch (const std::exception&) {
        }
    }
    std::printf("indexed %zu textures (%zu PCSX2 names)\n", index.size(), index.names());
    const tp::Pcsx2Import r = tp::import_pcsx2_pack(pack, index, mod + "/textures", [&](const std::string& p) {
        const gt3r::Volume::Entry* e = vol.find(p);
        return e ? std::optional<Bytes>(vol.read(*e)) : std::nullopt;
    });
    if (!gt3r::host_path_exists(mod + "/mod.ini")) {
        const std::string ini = "[mod]\nname = PCSX2 texture pack\ndescription = Converted from a PCSX2 texture pack.\n";
        gt3r::write_host_file(mod + "/mod.ini", Bytes(ini.begin(), ini.end()));
    }
    std::printf("%zu pictures: %zu converted (%zu by name), %zu neither named nor dumped, %zu not recognized, %zu failed\n",
                r.pictures, r.converted, r.named, r.no_dump.size(), r.unmatched.size(), r.failed.size());
    for (const std::string& n : r.unmatched) std::printf("  not recognised: %s\n", n.c_str());
    for (const std::string& n : r.no_dump) std::printf("  not named, no dump: %s\n", n.c_str());
    for (const std::string& n : r.failed) std::printf("  failed: %s\n", n.c_str());
    return r.failed.empty() ? 0 : 1;
}

} // namespace gt4r::tool
