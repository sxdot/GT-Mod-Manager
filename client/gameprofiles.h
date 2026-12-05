#pragma once

#include <QString>

struct GameProfile {
    QString key;
    QString label;
    QString application;
    QString environment;
    QString executable;

    QString modsDirectory() const;
    // Whether the game is running now (it reads its mods folder only when it starts).
    bool running() const;
};

const GameProfile &gameProfile(const QString &key);
