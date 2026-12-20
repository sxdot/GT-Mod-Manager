#include "updater.h"

#include "installerclient.h"

#include <QApplication>
#include <QCryptographicHash>
#include <QDesktopServices>
#include <QDir>
#include <QDirIterator>
#include <QFile>
#include <QFileInfo>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMessageBox>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QPointer>
#include <QProcess>
#include <QProgressDialog>
#include <QPushButton>
#include <QRegularExpression>
#include <QSaveFile>
#include <QSettings>
#include <QTimer>
#include <QVersionNumber>
#include <QWidget>

#include <functional>
#include <memory>

namespace {

constexpr qint64 maxPackageBytes = qint64(1) << 30;
const char *const skippedKey = "updates/skipped";
// Names the Windows install leaves behind while it updates; removed on the next start.
const QString stagingName = QStringLiteral(".gtmm-update");
const QString packageName = QStringLiteral(".gtmm-update.zip");

enum class Mode { AppImage, WindowsZip, Notify };

bool writableDir(const QString &path)
{
    QFile probe(QDir(path).filePath(QStringLiteral(".gtmm-write-test")));
    if (!probe.open(QIODevice::WriteOnly))
        return false;
    probe.close();
    probe.remove();
    return true;
}

bool windowsInstall()
{
#ifdef Q_OS_WIN
    return QFileInfo::exists(QDir(QCoreApplication::applicationDirPath()).filePath(QStringLiteral("Qt6Core.dll")));
#else
    return false;
#endif
}

// Installed by pacman (the AUR or n0yd gt-mod-manager-bin package unpacks the AppImage into /opt/gt-mod-manager) or
// another package manager: never replaced here, only reported.
bool packageManaged()
{
    const QString dir = QCoreApplication::applicationDirPath();
    return dir.startsWith(QStringLiteral("/opt/gt-mod-manager/")) || dir == QStringLiteral("/opt/gt-mod-manager") ||
           dir.startsWith(QStringLiteral("/usr/"));
}

Mode updateMode()
{
    if (packageManaged())
        return Mode::Notify;
    const QString appImage = qEnvironmentVariable("APPIMAGE");
    if (!appImage.isEmpty()) {
        const QFileInfo file(appImage);
        return file.isFile() && writableDir(file.absolutePath()) ? Mode::AppImage : Mode::Notify;
    }
    if (windowsInstall() && writableDir(QCoreApplication::applicationDirPath()) &&
        !InstallerClient::bundled(QStringLiteral("gtmodinstall")).isEmpty())
        return Mode::WindowsZip;
    return Mode::Notify;
}

// Files a previous Windows update renamed aside (they were in use while it ran).
void removeLeftovers()
{
    if (!windowsInstall())
        return;
    const QDir app(QCoreApplication::applicationDirPath());
    QDirIterator it(app.path(), {QStringLiteral("*.old")}, QDir::Files | QDir::Hidden, QDirIterator::Subdirectories);
    while (it.hasNext())
        QFile::remove(it.next());
    QDir(app.filePath(stagingName)).removeRecursively();
    QFile::remove(app.filePath(packageName));
}

// Moves every file of staged over the app's own, keeping each replaced file as <name>.old until the next start
// (Windows allows renaming a running program and its loaded libraries, not overwriting them). Undone on failure.
bool swapIn(const QDir &app, const QDir &staged, QString *error)
{
    QStringList files;
    QDirIterator it(staged.path(), QDir::Files | QDir::Hidden, QDirIterator::Subdirectories);
    while (it.hasNext())
        files << staged.relativeFilePath(it.next());
    struct Placed {
        QString target;
        bool replaced;
    };
    QList<Placed> placed;
    const auto undo = [&placed] {
        for (auto step = placed.crbegin(); step != placed.crend(); ++step) {
            QFile::remove(step->target);
            if (step->replaced)
                QFile::rename(step->target + QStringLiteral(".old"), step->target);
        }
    };
    for (const QString &relative : files) {
        const QString target = app.filePath(relative);
        const QString old = target + QStringLiteral(".old");
        app.mkpath(QFileInfo(relative).path());
        QFile::remove(old);
        const bool replaced = QFileInfo::exists(target);
        if (replaced && !QFile::rename(target, old)) {
            undo();
            *error = QStringLiteral("Could not replace %1.").arg(QDir::toNativeSeparators(target));
            return false;
        }
        if (!QFile::rename(staged.filePath(relative), target)) {
            if (replaced)
                QFile::rename(old, target);
            undo();
            *error = QStringLiteral("Could not move the new %1 into place.").arg(QDir::toNativeSeparators(target));
            return false;
        }
        placed.append({target, replaced});
    }
    return true;
}

class Updater final : public QObject {
public:
    explicit Updater(QWidget *window) : QObject(window), window_(window)
    {
        const QString override = qEnvironmentVariable("GTMODMANAGER_UPDATE_API");
        if (override.isEmpty()) {
            api_ = QUrl(QStringLiteral("https://api.github.com/repos/sxdot/GT-Mod-Manager/releases/latest"));
            downloads_ = QStringLiteral("https://github.com/sxdot/GT-Mod-Manager/releases/download/");
        } else {
            // A local test server: packages must come from the same origin.
            api_ = QUrl(override);
            downloads_ = api_.adjusted(QUrl::RemovePath | QUrl::RemoveQuery | QUrl::RemoveFragment).toString() +
                         QStringLiteral("/");
        }
    }

    void check()
    {
        QNetworkReply *reply = network_.get(request(api_, true));
        connect(reply, &QNetworkReply::finished, this, [this, reply] {
            reply->deleteLater();
            // A launch check stays quiet when it cannot reach GitHub.
            if (reply->error() == QNetworkReply::NoError)
                offer(QJsonDocument::fromJson(reply->readAll()).object());
        });
    }

private:
    QNetworkRequest request(const QUrl &url, bool json) const
    {
        QNetworkRequest request(url);
        request.setHeader(QNetworkRequest::UserAgentHeader,
            QStringLiteral("GTModManager/%1").arg(QCoreApplication::applicationVersion()));
        if (json)
            request.setRawHeader("Accept", "application/vnd.github+json");
        request.setTransferTimeout(json ? 20000 : 60000);
        return request;
    }

    bool trusted(const QUrl &url) const
    {
        return url.isValid() && url.toString().startsWith(downloads_);
    }

    // Whether version `a` is newer than `b`: their numbers first, then a release candidate ("1.0rc2": rc 2) before the
    // release itself ("1.0"), so 1.0rc1 < 1.0rc2 < 1.0. False when either is no version.
    static bool newer(const QString &a, const QString &b)
    {
        int ai = 0, bi = 0;
        // normalized(): trailing zeros dropped, so the tag v1.6.0 equals the app's own "1.6" (Qt counts 1.6.0 > 1.6)
        const QVersionNumber va = QVersionNumber::fromString(a, &ai).normalized(),
                             vb = QVersionNumber::fromString(b, &bi).normalized();
        if (va.isNull() || vb.isNull())
            return false;
        if (const int c = QVersionNumber::compare(va, vb); c != 0)
            return c > 0;
        auto rc = [](const QString &suffix) { // the candidate's number; a release counts as past every candidate
            const QString s = suffix.trimmed().toLower();
            if (s.isEmpty())
                return 1 << 30;
            bool ok = false;
            const int n = s.startsWith(QStringLiteral("rc")) ? s.mid(2).toInt(&ok) : 0;
            return ok ? n : -1;
        };
        return rc(a.mid(ai)) > rc(b.mid(bi));
    }

    void offer(const QJsonObject &release)
    {
        tag_ = release.value(QStringLiteral("tag_name")).toString();
        const QString latestText = tag_.mid(tag_.startsWith(u'v') ? 1 : 0);
        const QString currentText = QCoreApplication::applicationVersion();
        if (!newer(latestText, currentText) || release.value(QStringLiteral("draft")).toBool() ||
            release.value(QStringLiteral("prerelease")).toBool() || QSettings().value(skippedKey).toString() == tag_ ||
            !window_)
            return;
        const QUrl page(release.value(QStringLiteral("html_url")).toString());

        mode_ = updateMode();
        const QString suffix = mode_ == Mode::AppImage     ? QStringLiteral("x86_64.AppImage") // GTModManager-x86_64.AppImage, as releases name it
                               : mode_ == Mode::WindowsZip ? QStringLiteral("-windows-x64.zip")
                                                            : QString();
        if (mode_ != Mode::Notify) {
            for (const QJsonValue &value : release.value(QStringLiteral("assets")).toArray()) {
                const QJsonObject asset = value.toObject();
                const QString name = asset.value(QStringLiteral("name")).toString();
                const QUrl url(asset.value(QStringLiteral("browser_download_url")).toString());
                if (name == QStringLiteral("SHA256SUMS") && trusted(url))
                    sums_ = url;
                else if (name.endsWith(suffix) && !name.contains(u'/') && trusted(url)) {
                    asset_ = url;
                    assetName_ = name;
                    size_ = asset.value(QStringLiteral("size")).toInteger();
                }
            }
            if (asset_.isEmpty() || sums_.isEmpty() || size_ < 1 || size_ > maxPackageBytes)
                mode_ = Mode::Notify;
        }

        QMessageBox box(window_);
        box.setIcon(QMessageBox::Information);
        box.setWindowTitle(QStringLiteral("Update available"));
        box.setText(QStringLiteral("GT Mod Manager %1 is available. You have %2.")
                        .arg(latestText, currentText));
        QString how;
        if (mode_ != Mode::Notify)
            how = QStringLiteral("Update now downloads it, replaces this copy and restarts GT Mod Manager.");
        else if (packageManaged())
            how = QStringLiteral("This copy was installed by your package manager, so it is not updated here. "
                                 "Update it with your package manager (for example pacman -Syu or your AUR helper).");
        else
            how = QStringLiteral("This copy cannot update itself. Download the new release from its page.");
        box.setInformativeText(how);
        const QString notes = release.value(QStringLiteral("body")).toString().trimmed();
        if (!notes.isEmpty())
            box.setDetailedText(notes);
        QPushButton *update = mode_ != Mode::Notify
                                  ? box.addButton(QStringLiteral("Update now"), QMessageBox::AcceptRole)
                                  : nullptr;
        QPushButton *open = mode_ == Mode::Notify && !packageManaged() && page.isValid() && page.scheme() == QStringLiteral("https")
                                ? box.addButton(QStringLiteral("Open release page"), QMessageBox::AcceptRole)
                                : nullptr;
        QPushButton *skip = box.addButton(QStringLiteral("Skip this version"), QMessageBox::RejectRole);
        QPushButton *later = box.addButton(QStringLiteral("Later"), QMessageBox::RejectRole);
        box.setDefaultButton(update ? update : open ? open : later);
        box.setEscapeButton(later);
        box.exec();
        if (box.clickedButton() == skip)
            QSettings().setValue(skippedKey, tag_);
        else if (open && box.clickedButton() == open)
            QDesktopServices::openUrl(page);
        else if (update && box.clickedButton() == update)
            fetchSums();
    }

    void fail(const QString &message)
    {
        if (progress_)
            progress_->deleteLater();
        if (window_)
            QMessageBox::warning(window_, QStringLiteral("Update failed"),
                QStringLiteral("GT Mod Manager was not updated.\n\n%1").arg(message));
    }

    void fetchSums()
    {
        progress_ = new QProgressDialog(QStringLiteral("Downloading GT Mod Manager %1…").arg(tag_),
            QStringLiteral("Cancel"), 0, 100, window_);
        progress_->setWindowTitle(QStringLiteral("Updating GT Mod Manager"));
        progress_->setWindowModality(Qt::WindowModal);
        progress_->setMinimumDuration(0);
        progress_->setAutoClose(false);
        progress_->setAutoReset(false);
        progress_->setValue(0);
        QNetworkReply *reply = network_.get(request(sums_, false));
        connect(progress_, &QProgressDialog::canceled, reply, &QNetworkReply::abort);
        connect(reply, &QNetworkReply::finished, this, [this, reply] {
            reply->deleteLater();
            if (reply->error() == QNetworkReply::OperationCanceledError)
                return progress_->deleteLater();
            if (reply->error() != QNetworkReply::NoError)
                return fail(reply->errorString());
            static const QRegularExpression line(QStringLiteral("^([0-9a-f]{64}) [ *](.+)$"),
                QRegularExpression::MultilineOption);
            auto lines = line.globalMatch(QString::fromUtf8(reply->read(1 << 20)));
            while (lines.hasNext()) {
                const auto match = lines.next();
                if (match.captured(2).trimmed() == assetName_)
                    checksum_ = match.captured(1);
            }
            if (checksum_.isEmpty())
                return fail(QStringLiteral("The release lists no checksum for %1.").arg(assetName_));
            download();
        });
    }

    void download()
    {
        if (mode_ == Mode::AppImage) {
            // Written beside the AppImage and renamed over it only once complete and verified.
            output_ = std::make_unique<QSaveFile>(qEnvironmentVariable("APPIMAGE"));
        } else {
            const QDir app(QCoreApplication::applicationDirPath());
            QDir(app.filePath(stagingName)).removeRecursively();
            output_ = std::make_unique<QFile>(app.filePath(packageName));
        }
        if (!output_->open(QIODevice::WriteOnly))
            return fail(output_->errorString());
        hash_.reset();
        received_ = 0;
        writeError_.clear();
        QNetworkReply *reply = network_.get(request(asset_, false));
        connect(progress_, &QProgressDialog::canceled, reply, &QNetworkReply::abort);
        // A window-modal progress dialog runs events while it updates, so finished can arrive inside readyRead:
        // it is queued, and both read through consume.
        connect(reply, &QNetworkReply::readyRead, this, [this, reply] {
            if (consume(reply) && progress_)
                progress_->setValue(int(received_ * 100 / size_));
        });
        connect(reply, &QNetworkReply::finished, this, [this, reply] {
            if (!output_)
                return;
            consume(reply);
            reply->deleteLater();
            const bool canceled = progress_ && progress_->wasCanceled();
            QString problem;
            if (!writeError_.isEmpty())
                problem = writeError_;
            else if (reply->error() != QNetworkReply::NoError && !canceled)
                problem = reply->errorString();
            else if (!canceled && received_ != size_)
                problem = QStringLiteral("The download is incomplete.");
            else if (!canceled && QString::fromLatin1(hash_.result().toHex()) != checksum_)
                problem = QStringLiteral("The download failed SHA-256 verification.");
            if (canceled || !problem.isEmpty()) {
                // A QSaveFile is discarded unwritten when destroyed (it must not be closed).
                if (mode_ == Mode::WindowsZip) {
                    output_->close();
                    QFile::remove(output_->fileName());
                }
                output_.reset();
                return canceled ? progress_->deleteLater() : fail(problem);
            }
            if (mode_ == Mode::AppImage)
                installAppImage();
            else
                installWindows();
        }, Qt::QueuedConnection);
    }

    // Writes and hashes what has arrived; false once the download went wrong (and was aborted).
    bool consume(QNetworkReply *reply)
    {
        if (!output_ || !writeError_.isEmpty())
            return false;
        const QByteArray data = reply->readAll();
        received_ += data.size();
        if (received_ > size_)
            writeError_ = QStringLiteral("The download is larger than the release says.");
        else if (output_->write(data) != data.size())
            writeError_ = output_->errorString();
        if (!writeError_.isEmpty()) {
            reply->abort();
            return false;
        }
        hash_.addData(data);
        return true;
    }

    void installAppImage()
    {
        auto *save = static_cast<QSaveFile *>(output_.get());
        const QString path = save->fileName();
        if (!save->commit())
            return fail(save->errorString());
        output_.reset();
        QFile::setPermissions(path, QFile::permissions(path) | QFile::ExeOwner | QFile::ExeGroup | QFile::ExeOther |
                                        QFile::ReadOwner | QFile::ReadGroup | QFile::ReadOther);
        restart(path);
    }

    void installWindows()
    {
        output_->close();
        const QString package = output_->fileName();
        output_.reset();
        const QDir app(QCoreApplication::applicationDirPath());
        const QString staged = app.filePath(stagingName);
        progress_->setLabelText(QStringLiteral("Unpacking GT Mod Manager %1…").arg(tag_));
        progress_->setRange(0, 0);
        progress_->setCancelButton(nullptr);
        auto *process = new QProcess(this);
        process->setProcessChannelMode(QProcess::MergedChannels);
        connect(process, &QProcess::finished, this, [this, process, package, staged, app](int code, QProcess::ExitStatus status) {
            process->deleteLater();
            QFile::remove(package);
            if (status != QProcess::NormalExit || code != 0) {
                QDir(staged).removeRecursively();
                const QString output = QString::fromUtf8(process->readAll()).trimmed();
                return fail(output.isEmpty() ? QStringLiteral("The package could not be unpacked.") : output);
            }
            QString error;
            if (!swapIn(app, QDir(staged), &error)) {
                QDir(staged).removeRecursively();
                return fail(error);
            }
            QDir(staged).removeRecursively();
            restart(app.filePath(QStringLiteral("gtmodmanager.exe")));
        });
        connect(process, &QProcess::errorOccurred, this, [this, process](QProcess::ProcessError error) {
            if (error == QProcess::FailedToStart) {
                process->deleteLater();
                fail(process->errorString());
            }
        });
        process->start(InstallerClient::bundled(QStringLiteral("gtmodinstall")),
            {QStringLiteral("-operation"), QStringLiteral("extract-update"), QStringLiteral("-archive"),
                QDir::toNativeSeparators(package), QStringLiteral("-sha256"), checksum_, QStringLiteral("-dest"),
                QDir::toNativeSeparators(staged)});
    }

    void restart(const QString &program)
    {
        if (progress_)
            progress_->deleteLater();
        if (!QProcess::startDetached(program, QCoreApplication::arguments().mid(1))) {
            if (window_)
                QMessageBox::information(window_, QStringLiteral("Update installed"),
                    QStringLiteral("GT Mod Manager %1 is installed. Start it again to use it.").arg(tag_));
        }
        QCoreApplication::quit();
    }

    QPointer<QWidget> window_;
    QNetworkAccessManager network_;
    QUrl api_;
    QString downloads_;
    QString tag_;
    Mode mode_ = Mode::Notify;
    QUrl asset_;
    QUrl sums_;
    QString assetName_;
    qint64 size_ = 0;
    QString checksum_;
    QPointer<QProgressDialog> progress_;
    std::unique_ptr<QFileDevice> output_;
    QCryptographicHash hash_{QCryptographicHash::Sha256};
    qint64 received_ = 0;
    QString writeError_;
};

} // namespace

void checkForUpdates(QWidget *window)
{
#ifdef Q_OS_ANDROID
    Q_UNUSED(window);
    return; // An APK is updated by installing the new one.
#endif
    // Leftovers of an update are still in use until the previous copy has exited.
    QTimer::singleShot(5000, window, removeLeftovers);
    if (qEnvironmentVariableIntValue("GTMODMANAGER_NO_UPDATE_CHECK"))
        return;
    auto *updater = new Updater(window);
    QTimer::singleShot(1500, updater, [updater] { updater->check(); });
}
