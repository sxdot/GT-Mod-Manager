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
    if (QFileInfo(mod.filePath(relative)).isFile())
        return Found::Yes;
    QDir dir = mod;
    const QStringList parts = QDir::fromNativeSeparators(relative).split(u'/', Qt::SkipEmptyParts);
    for (qsizetype i = 0; i < parts.size(); ++i) {
        bool matched = false;
        const auto filter = i + 1 == parts.size() ? QDir::Files : QDir::Dirs | QDir::NoDotAndDotDot;
        for (const QString &entry : dir.entryList(filter)) {
            if (entry.compare(parts[i], Qt::CaseInsensitive) == 0) {
                if (i + 1 == parts.size())
                    return Found::OtherCase;
                dir.cd(entry);
                matched = true;
                break;
            }
        }
        if (!matched)
            return Found::No;
    }
    return Found::No;
}
}

QList<ModFinding> checkModFolder(const QString &folder, const QString &game, const QSet<QString> *discCars)
{
    QList<ModFinding> out;
    const QDir mod(folder);
    // GT4 SpecII Revisited reads GT4 Revisited's car files.
    const QString rules = game == u"gt3r"_s ? game : u"gt4r"_s;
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
        finding.errors = carProblems(file, rules, &finding.warnings);
        const QString label = file.value(u"car"_s, u"label"_s);
        if (!label.isEmpty() && label + u".ini"_s != name)
            finding.warnings.append(u"Label \"%1\" is not the file's name."_s.arg(label));
        const QString donor = file.value(u"car"_s, u"donor"_s);
        if (discCars && !discCars->isEmpty() && !donor.isEmpty() && !discCars->contains(donor) && !usesRecords(file, rules)) {
            if (file.has(u"car"_s, u"records"_s))
                finding.warnings.append(u"Donor \"%1\" is not a car of this disc: the car's records are used instead."_s.arg(donor));
            else
                finding.errors.append(u"Donor \"%1\" is not a car of this disc, so the game leaves the car out."_s.arg(donor));
        }
        // The files the car names: its model files, dealer pictures, records and (SpecII) dealer photos.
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
        if (!finding.errors.isEmpty() || !finding.warnings.isEmpty())
            out.append(finding);
    }
    return out;
}
