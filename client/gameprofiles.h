#pragma once

#include <QString>
#include <QStringList>

#include <utility>

struct GameProfile {
    QString key;
    QString label;
    QString application;
    QString environment;
    QString executable;
    // Android: the game's package names (release first), and its folder's document id in its documents provider.
    QStringList androidPackages;
    QString androidRoot;

    QString modsDirectory() const;
    // Whether the game is running now (it reads its mods folder only when it starts).
    bool running() const;
};

const GameProfile &gameProfile(const QString &key);
// The games the app lists: gt3r, gt4r, specii and tt-rspec.
QStringList gameKeys();
// Those whose discs the converters read (Tourist Trophy's is not one).
QStringList discGameKeys();
// An installer key (<game>-<slug>) in its two parts.
std::pair<QString, QString> splitInstallKey(const QString &key);
