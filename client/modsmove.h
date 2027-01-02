#pragma once

#include <QString>

#include <atomic>

// GT4 R-Spec (GT4 SpecII Revisited) shares GT4 Revisited's data folder on a computer. r-spec-mods.txt in that folder names a
// mods folder of its own (UTF-8, a whole path on a line of its own; lines starting with # are notes). The game makes the
// file, naming no folder, when it starts: where there is none, no version that reads it has run.
QString rSpecModsFileName();
// The mods folder the file names, when it is there ("": none, the data folder's own is used).
QString readRSpecMods(const QString &file);
// Names `folder` ("": none) in the file. Returns the problem, if any.
QString writeRSpecMods(const QString &file, const QString &folder);

struct CopyProgress {
    std::atomic<qint64> total{0}, done{0}; // bytes
    std::atomic<bool> cancel{false};
};

// Copies the mods folder `source` ("": none, an empty one is made) to `home`/mods, with GT Mod Manager's records of what it
// installed (the .gtmodmanager-… folder beside it: server/internal/installer). `source` is not changed. On a problem or a
// cancel, which it returns, `home` holds nothing of it.
QString copyModsFolder(const QString &source, const QString &home, CopyProgress &progress);
