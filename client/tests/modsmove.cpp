// GT4 R-Spec's own mods folder: the file that names it, and the copy of the mods it starts with.
#include "gameprofiles.h"
#include "modsmove.h"

#include <QCoreApplication>
#include <QCryptographicHash>
#include <QDebug>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QTemporaryDir>

#define CHECK(x) do { if (!(x)) { qCritical() << __LINE__ << #x; return 1; } } while (0)

static bool put(const QString &path, const QByteArray &data)
{
    QDir().mkpath(QFileInfo(path).path());
    QFile file(path);
    return file.open(QIODevice::WriteOnly) && file.write(data) == data.size();
}

static QByteArray get(const QString &path)
{
    QFile file(path);
    return file.open(QIODevice::ReadOnly) ? file.readAll() : QByteArray("(none)");
}

int main(int argc, char **argv)
{
    QCoreApplication app(argc, argv);
    QTemporaryDir made;
    const QString temp = QFileInfo(made.path()).canonicalFilePath();
    const QDir dir(temp);
    qputenv("GT4R_DATA_DIR", dir.filePath("data").toUtf8());
    const QString mods = dir.filePath("data/mods"), file = dir.filePath("data/" + rSpecModsFileName());
    // (The installer's records of a folder named mods: .gtmodmanager- and the first 6 bytes of its name's SHA-256.)
    const QString records = ".gtmodmanager-" + QString(QCryptographicHash::hash("mods", QCryptographicHash::Sha256).left(6).toHex());
    CHECK(put(mods + "/car/mod.ini", "[mod]") && put(mods + "/car/.hidden", "h") && put(mods + "/other/files/a.bin", QByteArray(100000, 'x')));
    CHECK(put(dir.filePath("data/" + records + "/state.json"), "{}"));
    const auto &specii = gameProfile("specii"), &gt4 = gameProfile("gt4r");
    CHECK(specii.modsDirectory() == mods && gt4.modsDirectory() == mods);

    // No folder named, one that is gone, one that is not whole: the shared folder.
    CHECK(writeRSpecMods(file, {}).isEmpty() && specii.modsDirectory() == mods);
    CHECK(put(file, "# note\n" + dir.filePath("gone").toUtf8() + "\n") && specii.modsDirectory() == mods);
    CHECK(put(file, "data/mods\n") && readRSpecMods(file).isEmpty());

    CopyProgress progress;
    const QString home = dir.filePath(QString::fromUtf8("Spiele Ö/GT4 R-Spec"));
    CHECK(copyModsFolder(mods, home, progress).isEmpty());
    CHECK(progress.done == progress.total && progress.total > 100000);
    CHECK(get(home + "/mods/car/mod.ini") == "[mod]" && get(home + "/mods/car/.hidden") == "h");
    CHECK(get(home + "/mods/other/files/a.bin").size() == 100000 && get(home + "/" + records + "/state.json") == "{}");
    CHECK(get(mods + "/car/mod.ini") == "[mod]" && !QFileInfo::exists(home + "/.gtmm-moving"));
    CHECK(writeRSpecMods(file, home + "/mods").isEmpty());
    CHECK(specii.modsDirectory() == home + "/mods" && gt4.modsDirectory() == mods);

    // A place that holds mods is not written over, and neither a cancel nor a place inside the mods leaves anything.
    CopyProgress again;
    CHECK(!copyModsFolder(mods, home, again).isEmpty() && get(home + "/mods/car/mod.ini") == "[mod]");
    CopyProgress canceled;
    canceled.cancel = true;
    CHECK(!copyModsFolder(mods, dir.filePath("canceled"), canceled).isEmpty() && !QFileInfo::exists(dir.filePath("canceled")));
    CopyProgress inside;
    CHECK(!copyModsFolder(mods, mods + "/own", inside).isEmpty() && !QFileInfo::exists(mods + "/own"));
    CopyProgress empty;
    CHECK(copyModsFolder({}, dir.filePath("empty"), empty).isEmpty() && QFileInfo(dir.filePath("empty/mods")).isDir());
#ifdef Q_OS_UNIX
    CHECK(QFile::link("../../outside", mods + "/car/out") && QFile::link("mod.ini", mods + "/car/in"));
    CopyProgress links;
    CHECK(copyModsFolder(mods, dir.filePath("links"), links).isEmpty());
    CHECK(QFileInfo(dir.filePath("links/mods/car/in")).symLinkTarget() == dir.filePath("links/mods/car/mod.ini"));
    CHECK(QFileInfo(dir.filePath("links/mods/car/out")).symLinkTarget() == dir.filePath("data/outside"));
#endif
    return 0;
}
