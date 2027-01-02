#include "modsmove.h"

#include <QCryptographicHash>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QSaveFile>

#include <filesystem>
#include <system_error>

namespace fs = std::filesystem;

namespace {
fs::path native(const QString &path) { return fs::path(path.toStdU16String()); }

// The installer's folder of records for a mods folder of this name.
QString recordsName(const QString &mods)
{
    return QStringLiteral(".gtmodmanager-") +
        QString::fromLatin1(QCryptographicHash::hash(mods.toUtf8(), QCryptographicHash::Sha256).left(6).toHex());
}

void measure(const fs::path &from, CopyProgress &progress)
{
    for (const fs::directory_entry &entry : fs::recursive_directory_iterator(from)) {
        if (progress.cancel)
            return;
        if (!entry.is_symlink() && entry.is_regular_file())
            progress.total += qint64(entry.file_size());
    }
}

// (Stops early when canceled: the caller looks.)
void copyTree(const fs::path &root, const fs::path &from, const fs::path &to, CopyProgress &progress)
{
    fs::create_directories(to);
    for (const fs::directory_entry &entry : fs::directory_iterator(from)) {
        if (progress.cancel)
            return;
        const fs::path target = to / entry.path().filename();
        if (entry.is_symlink()) {
            // A link keeps leading where it did: one out of the folder by its whole path.
            fs::path link = fs::read_symlink(entry.path());
            if (link.is_relative()) {
                const fs::path whole = (from / link).lexically_normal(), inside = whole.lexically_relative(root);
                if (inside.empty() || *inside.begin() == "..")
                    link = whole;
            }
            if (entry.is_directory())
                fs::create_directory_symlink(link, target);
            else
                fs::create_symlink(link, target);
        } else if (entry.is_directory()) {
            copyTree(root, entry.path(), target, progress);
        } else if (entry.is_regular_file()) {
            fs::copy_file(entry.path(), target);
            progress.done += qint64(entry.file_size());
        }
    }
}
}

QString rSpecModsFileName() { return QStringLiteral("r-spec-mods.txt"); }

QString readRSpecMods(const QString &file)
{
    QFile in(file);
    if (!in.open(QIODevice::ReadOnly))
        return {};
    QString text = QString::fromUtf8(in.read(64 * 1024));
    if (text.startsWith(QChar(0xFEFF)))
        text.remove(0, 1);
    for (const QString &each : text.split(u'\n')) {
        const QString line = each.trimmed();
        if (line.isEmpty() || line.startsWith(u'#'))
            continue;
        const QString path = QDir::cleanPath(QDir::fromNativeSeparators(line));
        return QDir::isAbsolutePath(path) && !QDir(path).isRoot() && QFileInfo(path).isDir() ? path : QString();
    }
    return {};
}

QString writeRSpecMods(const QString &file, const QString &folder)
{
    if (!folder.isEmpty() && (folder.trimmed() != folder || folder.contains(u'\n') || !QFileInfo(folder).isDir()))
        return QStringLiteral("GT4 R-Spec cannot use a folder with this name: %1").arg(QDir::toNativeSeparators(folder));
    QSaveFile out(file);
    QByteArray text("# The folder of GT4 R-Spec's mods, when it is not the one it shares with GT4 Revisited. GT Mod Manager writes it here.\n");
    if (!folder.isEmpty())
        text += QDir::toNativeSeparators(QDir::cleanPath(folder)).toUtf8() + '\n';
    if (!out.open(QIODevice::WriteOnly) || out.write(text) != text.size() || !out.commit())
        return QStringLiteral("Could not write %1: %2").arg(QDir::toNativeSeparators(file), out.errorString());
    return {};
}

QString copyModsFolder(const QString &source, const QString &home, CopyProgress &progress)
{
    const QString from = source.isEmpty() ? QString() : QFileInfo(source).canonicalFilePath();
    if (!source.isEmpty() && from.isEmpty())
        return QStringLiteral("The mods folder %1 is not there.").arg(QDir::toNativeSeparators(source));
    const QString mods = QDir(home).filePath(QStringLiteral("mods"));
    const QString records = QDir(home).filePath(recordsName(QStringLiteral("mods")));
    const QFileInfo there(mods);
    if ((there.exists() && (!there.isDir() || !QDir(mods).isEmpty(QDir::AllEntries | QDir::Hidden | QDir::System | QDir::NoDotAndDotDot))) ||
        QFileInfo::exists(records))
        return QStringLiteral("%1 already holds mods. Choose another place, or use Change… to play with that folder.")
            .arg(QDir::toNativeSeparators(home));

    const bool made = !QFileInfo::exists(home);
    const fs::path staging = native(QDir(home).filePath(QStringLiteral(".gtmm-moving")));
    QString problem;
    try {
        fs::create_directories(native(home));
        // (Where the folder really is, now that it exists: a link could lead back into the mods folder.)
        const QString real = QFileInfo(home).canonicalFilePath();
        if (!from.isEmpty() && (real == from || real.startsWith(from + u'/')))
            problem = QStringLiteral("Choose a place outside the mods folder itself.");
        if (problem.isEmpty()) {
            fs::remove_all(staging); // what a move that was cut short left
            fs::create_directories(staging / "mods");
            const QString old = from.isEmpty() ? QString() :
                QFileInfo(from).dir().filePath(recordsName(QFileInfo(from).fileName()));
            const bool recorded = !old.isEmpty() && QFileInfo(old).isDir();
            if (!from.isEmpty())
                measure(native(from), progress);
            if (recorded)
                measure(native(old), progress);
            if (!progress.cancel && fs::space(native(home)).available < std::uintmax_t(progress.total))
                problem = QStringLiteral("There is not enough free space: the mods take %1 MB.").arg(progress.total / 1000000 + 1);
            if (problem.isEmpty() && !from.isEmpty())
                copyTree(native(from), native(from), staging / "mods", progress);
            if (problem.isEmpty() && recorded)
                copyTree(native(old), native(old), staging / "records", progress);
            if (problem.isEmpty() && progress.cancel)
                problem = QStringLiteral("Moving was canceled.");
            if (problem.isEmpty()) {
                if (there.exists())
                    fs::remove(native(mods)); // (empty)
                if (recorded)
                    fs::rename(staging / "records", native(records));
                std::error_code error;
                fs::rename(staging / "mods", native(mods), error);
                if (error) {
                    std::error_code ignored;
                    if (recorded)
                        fs::remove_all(native(records), ignored); // (the copy just put there)
                    throw fs::filesystem_error("rename", native(mods), error);
                }
            }
        }
    } catch (const fs::filesystem_error &error) {
        problem = QStringLiteral("The mods could not be copied: %1 (%2)").arg(QString::fromStdString(error.code().message()),
            QDir::toNativeSeparators(QString::fromStdU16String(error.path1().u16string())));
    } catch (const std::exception &error) {
        problem = QStringLiteral("The mods could not be copied: %1").arg(QString::fromLocal8Bit(error.what()));
    }
    std::error_code ignored;
    fs::remove_all(staging, ignored);
    if (!problem.isEmpty() && made)
        fs::remove(native(home), ignored); // (only when empty)
    return problem;
}
