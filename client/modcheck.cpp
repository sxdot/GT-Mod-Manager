#include "modcheck.h"

#include "carfile.h"
#include "modrules.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>

#include <algorithm>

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

namespace {
// The .ini files of one of the mod's folders.
QStringList iniFiles(const QDir &mod, const QString &folder)
{
    return QDir(mod.filePath(folder)).entryList({u"*.ini"_s}, QDir::Files, QDir::Name);
}

bool readIni(const QDir &mod, ModFinding &finding, CarFile &file)
{
    QFile text(mod.filePath(finding.file));
    if (!text.open(QIODevice::ReadOnly)) {
        finding.errors.append(u"The file cannot be read."_s);
        return false;
    }
    file = CarFile(QString::fromUtf8(text.readAll()));
    return true;
}

// A file named by the mod's text, looked for in `at`: a missing one is an error when the game cannot do without it.
void checkNamed(const QDir &at, const QString &value, ModFinding &finding, bool fatal)
{
    const QString path = value.trimmed();
    if (path.isEmpty() || path.startsWith(u'/') || path.contains(".."_L1))
        return;
    switch (findFile(at, path)) {
    case Found::Yes:
        break;
    case Found::OtherCase:
        finding.warnings.append(u"%1 is there only with other capital letters; Linux, Android and macOS games may not find it."_s.arg(path));
        break;
    case Found::No:
        (fatal ? finding.errors : finding.warnings).append(u"%1 is missing from the mod."_s.arg(path));
        break;
    }
}

void checkCars(const QDir &mod, const QString &folder, const QString &game, const QSet<QString> *discCars, QList<ModFinding> &out)
{
    const bool bikes = game == u"tt-rspec"_s;
    for (const QString &name : iniFiles(mod, folder)) {
        ModFinding finding{folder + u'/' + name, {}, {}};
        CarFile file;
        if (readIni(mod, finding, file)) {
            finding.errors = carProblems(file, game, &finding.warnings);
            const auto car = [&](const QString &key) {
                const QString value = bikes ? file.value(u"bike"_s, key) : QString();
                return value.isEmpty() ? file.value(u"car"_s, key) : value;
            };
            const QString label = car(u"label"_s);
            if (!label.isEmpty() && label + u".ini"_s != name)
                finding.warnings.append(u"Label \"%1\" is not the file's name."_s.arg(label));
            const QString donor = car(u"donor"_s);
            if (discCars && !discCars->isEmpty() && !donor.isEmpty() && !discCars->contains(donor) && !usesRecords(file, game)) {
                if (file.has(u"car"_s, u"records"_s))
                    finding.warnings.append(u"Donor \"%1\" is not a car of this disc: the car's records are used instead."_s.arg(donor));
                else
                    finding.errors.append(u"Donor \"%1\" is not a car of this disc, so the game leaves the car out."_s.arg(donor));
            }
            // The files the car names: its model files, dealer pictures, records and (SpecII) dealer photos.
            QStringList named;
            static const QStringList figures{u"wheel"_s, u"wheel_front"_s, u"wheel_rear"_s, u"lower_mm"_s, u"exhaust"_s, u"wing"_s, u"driver"_s};
            for (const auto &[key, value] : file.entries(u"model"_s))
                if (!figures.contains(key, Qt::CaseInsensitive))
                    named.append(value);
            for (const QString &key : {u"picture"_s, u"thumb"_s, u"logo"_s})
                named.append(file.value(u"dealer"_s, key));
            named.append(car(u"records"_s));
            named.append(car(u"photos"_s).split(u','));
            for (const QString &path : std::as_const(named))
                if (namesFile(path.trimmed()))
                    checkNamed(mod, path, finding, true);
            // (without a sound of its own the car keeps its usual one)
            if (game == u"specii"_s)
                for (const auto &[key, value] : file.entries(u"sounds"_s))
                    checkNamed(mod, value, finding, false);
        }
        out.append(finding);
    }
}

void checkRSpec(const QDir &mod, const QString &game, QList<ModFinding> &out)
{
    const auto each = [&](const QString &folder, const auto &check) {
        for (const QString &name : iniFiles(mod, folder)) {
            ModFinding finding{folder + u'/' + name, {}, {}};
            CarFile file;
            if (readIni(mod, finding, file))
                check(file, QString(name).chopped(4), finding);
            out.append(finding);
        }
    };
    each(u"courses"_s, [&](const CarFile &file, const QString &label, ModFinding &finding) {
        const bool own = findFile(mod, u"files/crs/"_s + label) != Found::No;
        finding.errors = courseProblems(file, label, own, game, &finding.warnings);
        for (const auto &[key, value] : file.entries(u"pictures"_s))
            checkNamed(mod, value, finding, false);
        // A part, and [conditions] like, is another course's label or a file of the mod.
        for (const auto &[key, value] : file.entries(u"parts"_s))
            if (namesFile(value) || value.contains(u'/'))
                checkNamed(mod, value, finding, true);
        if (const QString base = file.value(u"course"_s, u"base"_s); namesFile(base) || base.contains(u'/'))
            checkNamed(mod, base, finding, true);
    });
    const auto hud = [&](const QString &path, const QDir &folder) {
        ModFinding finding{path, {}, {}};
        CarFile file;
        if (QFileInfo(mod.filePath(path)).size() > 256 * 1024)
            finding.errors.append(u"The file is over 256 KB."_s);
        else if (readIni(mod, finding, file)) {
            finding.errors = hudProblems(file, &finding.warnings);
            for (const QString &section : file.sections())
                checkNamed(folder, file.value(section, u"picture"_s), finding, false);
        }
        out.append(finding);
    };
    const QDir huds(mod.filePath(u"huds"_s));
    for (const QString &name : huds.entryList({u"*.ini"_s}, QDir::Files, QDir::Name))
        hud(u"huds/"_s + name, huds);
    for (const QString &name : huds.entryList(QDir::Dirs | QDir::NoDotAndDotDot, QDir::Name))
        if (QFileInfo(huds.filePath(name + u"/hud.ini"_s)).isFile())
            hud(u"huds/"_s + name + u"/hud.ini"_s, QDir(huds.filePath(name)));
    if (game != u"specii"_s)
        return;
    each(u"events"_s, [&](const CarFile &file, const QString &, ModFinding &finding) {
        finding.errors = eventProblems(file, &finding.warnings);
        for (const QString &key : {u"picture"_s, u"icon"_s})
            if (const QString value = file.value(u"event"_s, key); namesFile(value))
                checkNamed(mod, value, finding, false);
    });
    each(u"makers"_s, [&](const CarFile &file, const QString &key, ModFinding &finding) {
        finding.errors = makerProblems(file, key, &finding.warnings);
        for (const QString &picture : {u"icon"_s, u"logo"_s})
            checkNamed(mod, file.value(u"maker"_s, picture), finding, false);
    });
    each(u"wheels"_s, [&](const CarFile &file, const QString &name, ModFinding &finding) {
        finding.errors = wheelProblems(file, name, &finding.warnings);
        for (const QString &key : {u"model"_s, u"menu"_s, u"race"_s})
            if (const QString value = file.value(u"wheel"_s, key); !value.startsWith("disc:"_L1, Qt::CaseInsensitive))
                checkNamed(mod, value, finding, true);
    });
    each(u"liveries"_s, [&](const CarFile &file, const QString &, ModFinding &finding) {
        finding.errors = liveryProblems(file, false, &finding.warnings);
    });
    const QDir liveries(mod.filePath(u"liveries"_s));
    for (const QString &name : liveries.entryList(QDir::Dirs | QDir::NoDotAndDotDot, QDir::Name)) {
        ModFinding finding{u"liveries/"_s + name + u"/livery.ini"_s, {}, {}};
        CarFile file;
        if (!QFileInfo(mod.filePath(finding.file)).isFile())
            finding.warnings.append(u"The folder has no livery.ini, so the game does not read it."_s);
        else if (readIni(mod, finding, file))
            finding.errors = liveryProblems(file, !QDir(liveries.filePath(name)).entryList({u"*.png"_s, u"*.dds"_s}, QDir::Files).isEmpty(), &finding.warnings);
        out.append(finding);
    }
}
}

QList<ModFinding> checkModFolder(const QString &folder, const QString &game, const QSet<QString> *discCars)
{
    QList<ModFinding> out;
    const QDir mod(folder);
    ModFinding about{u"mod.ini"_s, {}, {}};
    CarFile ini;
    if (!QFileInfo(mod.filePath(u"mod.ini"_s)).isFile()) {
        // (the games load such a folder all the same, but not from a ZIP that has other folders beside it)
        about = {QString(), {}, {u"The folder has no mod.ini, so the game shows the folder's name and no version."_s}};
    } else if (readIni(mod, about, ini) && game == u"specii"_s) {
        about.warnings.append(modChipProblems(ini));
    }
    static const QStringList known{u"files"_s, u"textures"_s, u"replacements"_s, u"huds"_s, u"cars"_s, u"bikes"_s, u"liveries"_s, u"makers"_s,
        u"wheels"_s, u"courses"_s, u"events"_s, u"shaders"_s};
    const QStringList folders = mod.entryList(QDir::Dirs | QDir::NoDotAndDotDot);
    const bool content = std::any_of(folders.cbegin(), folders.cend(), [](const QString &name) { return known.contains(name.toLower()); }) ||
        ini.has(u"mod"_s, u"pcsx2_folder"_s);
    if (!content)
        about.errors.append(u"The folder has nothing a game loads (such as cars, courses, textures or files)."_s);
    const bool tt = game == u"tt-rspec"_s;
    if (tt && folders.contains(u"cars"_s))
        about.warnings.append(u"Tourist Trophy has no cars, so the game ignores the cars folder."_s);
    else if (!tt && folders.contains(u"bikes"_s))
        about.warnings.append(u"Only Tourist Trophy: R-Spec has bikes, so the game ignores the bikes folder."_s);
    out.append(about);
    checkCars(mod, tt ? u"bikes"_s : u"cars"_s, game, discCars, out);
    if (tt || game == u"specii"_s)
        checkRSpec(mod, game, out);
    out.removeIf([](const ModFinding &finding) { return finding.errors.isEmpty() && finding.warnings.isEmpty(); });
    return out;
}
