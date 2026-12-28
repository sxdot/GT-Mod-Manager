#include "modcheck.h"

#include "carfile.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>

using namespace Qt::StringLiterals;

namespace {
// A value that names a file of the mod: it has a file extension.
bool namesFile(const QString &value)
{
    const QString name = QFileInfo(value).fileName();
    const qsizetype dot = name.lastIndexOf(u'.');
    return dot > 0 && dot < name.size() - 1 && !name.mid(dot + 1).contains(u' ');
}

// Whether the mod has the file: exactly, else (warning) with other letter case.
enum class Found { Yes, OtherCase, No };
Found findFile(const QDir &mod, const QString &relative)
{
    // Name by name, by the names the folder lists: macOS and Windows find a file of any letter case, the other systems do not.
    QDir dir = mod;
    bool exact = true;
    const QStringList parts = QDir::fromNativeSeparators(relative).split(u'/', Qt::SkipEmptyParts);
    for (qsizetype i = 0; i < parts.size(); ++i) {
        const bool last = i + 1 == parts.size();
        const QStringList entries = dir.entryList(last ? QDir::Files : QDir::Dirs | QDir::NoDotAndDotDot);
        QString found;
        for (const QString &entry : entries) {
            if (entry == parts[i]) {
                found = entry;
                break;
            }
            if (found.isEmpty() && entry.compare(parts[i], Qt::CaseInsensitive) == 0)
                found = entry;
        }
        if (found.isEmpty())
            return Found::No;
        exact = exact && found == parts[i];
        if (!last && !dir.cd(found))
            return Found::No;
    }
    return parts.isEmpty() ? Found::No : exact ? Found::Yes : Found::OtherCase;
}
}

QList<ModFinding> checkModFolder(const QString &folder, const QString &game, const QSet<QString> *discCars)
{
    QList<ModFinding> out;
    const QDir mod(folder);
    if (!QFileInfo(mod.filePath(u"mod.ini"_s)).isFile())
        out.append({QString(), {u"The folder has no mod.ini, so the game does not load it."_s}, {}});
    for (const QString &name : QDir(mod.filePath(u"cars"_s)).entryList({u"*.ini"_s}, QDir::Files, QDir::Name)) {
        ModFinding finding{u"cars/"_s + name, {}, {}};
        QFile text(mod.filePath(finding.file));
        if (!text.open(QIODevice::ReadOnly)) {
            finding.errors.append(u"The file cannot be read."_s);
            out.append(finding);
            continue;
        }
        const CarFile file(QString::fromUtf8(text.readAll()));
        finding.errors = carProblems(file, game, &finding.warnings);
        const QString label = file.value(u"car"_s, u"label"_s);
        if (!label.isEmpty() && label + u".ini"_s != name)
            finding.warnings.append(u"Label \"%1\" is not the file's name."_s.arg(label));
        const QString donor = file.value(u"car"_s, u"donor"_s);
        if (discCars && !discCars->isEmpty() && !donor.isEmpty() && !discCars->contains(donor) && !usesRecords(file, game)) {
            if (file.has(u"car"_s, u"records"_s))
                finding.warnings.append(u"Donor \"%1\" is not a car of this disc: the car's records are used instead."_s.arg(donor));
            else
                finding.errors.append(u"Donor \"%1\" is not a car of this disc, so the game leaves the car out."_s.arg(donor));
        }
        // The files the car names: its model files, dealer pictures, records and (GT4 R-Spec) dealer photos.
        QStringList named;
        for (const auto &[key, value] : file.entries(u"model"_s))
            if (key != u"wheel"_s && key != u"lower_mm"_s)
                named.append(value);
        for (const QString &key : {u"picture"_s, u"thumb"_s, u"logo"_s})
            named.append(file.value(u"dealer"_s, key));
        named.append(file.value(u"car"_s, u"records"_s));
        for (const QString &photo : file.value(u"car"_s, u"photos"_s).split(u','))
            named.append(photo);
        for (QString path : named) {
            path = path.trimmed();
            if (path.isEmpty() || !namesFile(path) || path.startsWith(u'/') || path.contains(".."_L1))
                continue; // (carProblems reports paths outside the mod)
            switch (findFile(mod, path)) {
            case Found::Yes:
                break;
            case Found::OtherCase:
                finding.warnings.append(u"%1 is there only with other capital letters; Linux, Android and macOS games may not find it."_s.arg(path));
                break;
            case Found::No:
                finding.errors.append(u"%1 is missing from the mod."_s.arg(path));
                break;
            }
        }
        // GT4 R-Spec's own sounds: a car without the file still loads, with its usual sound.
        if (game == u"specii"_s)
            for (const auto &[key, value] : file.entries(u"sounds"_s))
                if (!value.isEmpty() && !value.startsWith(u'/') && !value.contains(".."_L1) && findFile(mod, value) != Found::Yes)
                    finding.warnings.append(u"%1 is missing from the mod: the car plays its usual sound."_s.arg(value));
        if (!finding.errors.isEmpty() || !finding.warnings.isEmpty())
            out.append(finding);
    }
    return out;
}
