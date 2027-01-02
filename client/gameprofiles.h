#pragma once

#include <QString>
#include <QStringList>

struct GameProfile {
    QString key;
    QString label;
    QString application;
    QString environment;
    QString executable;
    // Android: the game's package names (release first), and its folder's document id in its documents provider.
    QStringList androidPackages;
    QString androidRoot;

    // Where the game keeps its settings and saves (whether or not it is there yet), and its mods folder ("": none yet).
    QString dataDirectory() const;
    QString modsDirectory() const;
    // Whether the game is running now (it reads its mods folder only when it starts).
    bool running() const;
};

const GameProfile &gameProfile(const QString &key);
// The games the app lists: gt3r, gt4r and specii.
QStringList gameKeys();
