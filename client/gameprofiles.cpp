#include "gameprofiles.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QProcess>
#include <QStandardPaths>

namespace {
const GameProfile gt3{
    QStringLiteral("gt3r"), QStringLiteral("GT3-Revisited"), QStringLiteral("GT3Revisited"),
    QStringLiteral("GT3R_DATA_DIR"), QStringLiteral("gt3r"),
    {QStringLiteral("org.gt3revisited.gt3r"), QStringLiteral("org.gt3revisited.gt3r.debug")}, QStringLiteral("gt3r")
};
const GameProfile gt4{
    QStringLiteral("gt4r"), QStringLiteral("GT4-Revisited"), QStringLiteral("GT4Revisited"),
    QStringLiteral("GT4R_DATA_DIR"), QStringLiteral("gt4r"),
    {QStringLiteral("org.gt4revisited.gt4r"), QStringLiteral("org.gt4revisited.gt4r.debug")}, QStringLiteral("gt3r")
};
// GT4 R-Spec (GT4 SpecII Revisited until 1.2.0) keeps its data, mods folder included, where GT4 Revisited does
// (GT4R_DATA_DIR, else GT4Revisited), and its program has the same name (gt4r; gt4r-specii in the Arch package).
// On Android it is an app of its own, with its own folder in its own documents provider (root id gt3r, as GT4R's).
const GameProfile specii{
    QStringLiteral("specii"), QStringLiteral("GT4 R-Spec"), QStringLiteral("GT4Revisited"),
    QStringLiteral("GT4R_DATA_DIR"), QStringLiteral("gt4r-specii"),
    {QStringLiteral("org.gt4revisited.gt4r.specii"), QStringLiteral("org.gt4revisited.gt4r.specii.debug")}, QStringLiteral("gt3r")
};
}

const GameProfile &gameProfile(const QString &key)
{
    return key == gt3.key ? gt3 : key == specii.key ? specii : gt4;
}

QStringList gameKeys()
{
    return {gt3.key, gt4.key, specii.key};
}

QString GameProfile::modsDirectory() const
{
    QString root = qEnvironmentVariable(environment.toLatin1().constData());
    if (!root.isEmpty()) {
        const QString mods = QDir(root).absoluteFilePath(QStringLiteral("mods"));
        return QFileInfo(mods).isDir() ? mods : QString();
    }

    const QString program = QStandardPaths::findExecutable(executable);
    if (!program.isEmpty()) {
        const QDir directory = QFileInfo(QFileInfo(program).canonicalFilePath()).absoluteDir();
        if (QFileInfo(directory.filePath(QStringLiteral("portable.ini"))).isFile()) {
            const QString mods = directory.filePath(QStringLiteral("mods"));
            return QFileInfo(mods).isDir() ? mods : QString();
        }
    }

#if defined(Q_OS_WIN)
    root = qEnvironmentVariable("APPDATA");
    if (root.isEmpty())
        return {};
#elif defined(Q_OS_MACOS)
    root = QDir::home().filePath(QStringLiteral("Library/Application Support"));
#else
    root = qEnvironmentVariable("XDG_DATA_HOME");
    if (root.isEmpty() || QDir::isRelativePath(root))
        root = QDir::home().filePath(QStringLiteral(".local/share"));
#endif
    const QString path = QDir(root).filePath(application + u'/' + application + QStringLiteral("/mods"));
    return QFileInfo(path).isDir() ? path : QString();
}

#if defined(Q_OS_LINUX) && !defined(Q_OS_ANDROID)
// Whether a program is GT4 R-Spec's rather than GT4 Revisited's, by its path: the package's folder or name (gt4-r-spec-…,
// gt4r-specii), or its AppImage's mount (/tmp/.mount_ and the first six letters of the file's name).
static bool isRSpec(const QString &path)
{
    return path.contains(QStringLiteral("r-spec"), Qt::CaseInsensitive) || path.contains(QStringLiteral("specii"), Qt::CaseInsensitive) ||
        path.contains(QStringLiteral("/.mount_gt4-r-"), Qt::CaseInsensitive);
}
#endif

bool GameProfile::running() const
{
#if defined(Q_OS_ANDROID)
    return false; // Android lets no app see another's processes.
#elif defined(Q_OS_LINUX)
    // The process name (comm) of every process: the game's executable, or its AppImage's name.
    const QDir proc(QStringLiteral("/proc"));
    for (const QString &pid : proc.entryList(QDir::Dirs | QDir::NoDotAndDotDot)) {
        bool number = false;
        pid.toUInt(&number);
        if (!number)
            continue;
        QFile comm(proc.filePath(pid + QStringLiteral("/comm")));
        if (!comm.open(QIODevice::ReadOnly))
            continue;
        const QString name = QString::fromUtf8(comm.readAll()).trimmed();
        if (key != gt3.key && name.startsWith(gt4.executable, Qt::CaseInsensitive)) {
            if (isRSpec(name + u'\n' + QFile::symLinkTarget(proc.filePath(pid + QStringLiteral("/exe")))) == (key == specii.key))
                return true;
            continue;
        }
        if (name.compare(executable, Qt::CaseInsensitive) == 0 || name.startsWith(application, Qt::CaseInsensitive) ||
            name.startsWith(label, Qt::CaseInsensitive))
            return true;
    }
    return false;
#elif defined(Q_OS_WIN)
    QProcess list;
    list.start(QStringLiteral("tasklist"), {QStringLiteral("/NH"), QStringLiteral("/FO"), QStringLiteral("CSV")});
    if (!list.waitForFinished(3000))
        return false;
    const QString out = QString::fromLocal8Bit(list.readAllStandardOutput()).toLower();
    // (GT4 R-Spec's program is gt4r.exe too, which the list cannot tell from GT4 Revisited's.)
    return (key == specii.key && out.contains(QStringLiteral("\"gt4r.exe\""))) ||
        out.contains(QStringLiteral("\"") + executable.toLower() + QStringLiteral(".exe\"")) ||
        out.contains(QStringLiteral("\"") + application.toLower());
#else
    QProcess find;
    find.start(QStringLiteral("pgrep"), {QStringLiteral("-x"), executable});
    if (find.waitForFinished(3000) && find.exitCode() == 0)
        return true;
    if (key != specii.key)
        return false;
    QProcess shared; // GT4 R-Spec's program is gt4r too
    shared.start(QStringLiteral("pgrep"), {QStringLiteral("-x"), gt4.executable});
    return shared.waitForFinished(3000) && shared.exitCode() == 0;
#endif
}
