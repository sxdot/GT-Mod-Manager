#pragma once

// Which installed mods have a newer version on the site. The site answers with every public mod's newest version
// (/api/v1/mods/latest) and the comparison is made here, so the site is not told what is installed.

#include <QByteArray>
#include <QHash>
#include <QString>

struct LatestMod {
    QString game, slug, name, category, version;
};

// By installer key (<game>-<slug>); empty when the answer is not one.
QHash<QString, LatestMod> parseLatestMods(const QByteArray &answer);

// Whether `site` is a newer version than `installed`: 1.10 over 1.9, 2.0 over 2.0-rc1, not 1.0.0 over 1.0.
bool newerVersion(const QString &site, const QString &installed);
