#pragma once

// Validate: what in an installed mod folder would stop a game from loading it, or what it would ignore. No widgets here.

#include <QSet>
#include <QString>
#include <QStringList>

struct ModFinding {
    QString file;     // relative to the mod folder, such as cars/<label>.ini; empty: the folder itself
    QStringList errors, warnings;
};

// The problems of a mod folder for game (gt3r, gt4r or specii): mod.ini, each car file's keys, the files it names, and
// (when discCars is given) whether its donor is a car of the game's disc. Only findings with something to say are listed.
QList<ModFinding> checkModFolder(const QString &folder, const QString &game, const QSet<QString> *discCars = nullptr);
