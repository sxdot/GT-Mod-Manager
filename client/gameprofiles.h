#pragma once

#include <QString>

struct GameProfile {
    QString key;
    QString label;
    QString application;
    QString environment;
    QString executable;

    QString modsDirectory() const;
};

const GameProfile &gameProfile(const QString &key);
