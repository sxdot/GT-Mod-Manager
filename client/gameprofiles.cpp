#include "gameprofiles.h"

#include <QDir>
#include <QFileInfo>
#include <QStandardPaths>

namespace {
const GameProfile gt3{
    QStringLiteral("gt3r"), QStringLiteral("GT3-Revisited"), QStringLiteral("GT3Revisited"),
    QStringLiteral("GT3R_DATA_DIR"), QStringLiteral("gt3r")
};
const GameProfile gt4{
    QStringLiteral("gt4r"), QStringLiteral("GT4-Revisited"), QStringLiteral("GT4Revisited"),
    QStringLiteral("GT4R_DATA_DIR"), QStringLiteral("gt4r")
};
}

const GameProfile &gameProfile(const QString &key)
{
    return key == gt3.key ? gt3 : gt4;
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
