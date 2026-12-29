#include "modupdates.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QRegularExpression>
#include <QVersionNumber>

using namespace Qt::StringLiterals;

QHash<QString, LatestMod> parseLatestMods(const QByteArray &answer)
{
    static const QRegularExpression game(u"^(gt3r|gt4r|tt-rspec)$"_s), slug(u"^[a-z0-9][a-z0-9-]{1,79}$"_s),
        version(u"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$"_s);
    QHash<QString, LatestMod> out;
    for (const auto value : QJsonDocument::fromJson(answer).array()) {
        const QJsonObject object = value.toObject();
        const auto text = [&object](const char *key) { return object.value(QLatin1String(key)).toString(); };
        const LatestMod mod{text("game"), text("slug"), text("name").left(120), text("category"), text("version")};
        if (game.match(mod.game).hasMatch() && slug.match(mod.slug).hasMatch() && version.match(mod.version).hasMatch() && !mod.name.isEmpty())
            out.insert(mod.game + u'-' + mod.slug, mod);
    }
    return out;
}

bool newerVersion(const QString &site, const QString &installed)
{
    struct Version {
        QVersionNumber number;
        QString rest;
        bool before; // a version before the one it names, such as 2.0-rc1
    };
    const auto parse = [](QString text) {
        text = text.toLower();
        if (text.size() > 1 && text[0] == u'v' && text[1].isDigit())
            text.remove(0, 1);
        qsizetype end = 0;
        const QVersionNumber number = QVersionNumber::fromString(text, &end).normalized();
        static const QRegularExpression early(u"^[._-]*(rc|beta|alpha|pre|b\\d|a\\d)"_s);
        const QString rest = text.mid(end);
        return Version{number, rest, early.match(rest).hasMatch()};
    };
    const Version a = parse(site), b = parse(installed);
    if (const int order = QVersionNumber::compare(a.number, b.number); order != 0)
        return order > 0;
    if (a.rest == b.rest)
        return false;
    if (a.before != b.before)
        return b.before;
    // The rest part by part, numbers as numbers: 2026-12-28 over 2026-12-9.
    static const QRegularExpression part(u"\\d+|\\D+"_s);
    auto left = part.globalMatch(a.rest), right = part.globalMatch(b.rest);
    while (left.hasNext() && right.hasNext()) {
        const QString x = left.next().captured(), y = right.next().captured();
        bool number = false, other = false;
        const qulonglong n = x.toULongLong(&number), m = y.toULongLong(&other);
        if (number && other ? n != m : x != y)
            return number && other ? n > m : x > y;
    }
    return left.hasNext();
}
