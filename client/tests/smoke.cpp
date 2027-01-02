#include "gameprofiles.h"
#include "mainwindow.h"
#include "modsmove.h"

#include <QApplication>
#include <QBuffer>
#include <QImage>
#include <QLabel>
#include <QCryptographicHash>
#include <QComboBox>
#include <QColor>
#include <QPlainTextEdit>
#include <QDebug>
#include <QDir>
#include <QElapsedTimer>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QLineEdit>
#include <QMessageBox>
#include <QSettings>
#include <QListWidget>
#include <QMainWindow>
#include <QPushButton>
#include <QStatusBar>
#include <QTcpServer>
#include <QTcpSocket>
#include <QTemporaryDir>
#include <QThread>
#include <QTimer>
#include <QUrl>

template<class Predicate>
bool waitFor(Predicate predicate)
{
    QElapsedTimer timer;
    timer.start();
    while (!predicate() && timer.elapsed() < 5000) {
        QCoreApplication::processEvents();
        QThread::msleep(5);
    }
    return predicate();
}

int main(int argc, char **argv)
{
    QCoreApplication::setAttribute(Qt::AA_DontUseNativeDialogs);
    QApplication app(argc, argv);
    QTemporaryDir temp;
    QCoreApplication::setOrganizationName(QStringLiteral("GTModManagerTest"));
    QCoreApplication::setApplicationName(QStringLiteral("Desktop smoke test"));
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, temp.path());
    qputenv("GT4R_DATA_DIR", temp.path().toUtf8());
    // (The player's own GT3 Revisited profile stays out of the Installed mods view.)
    QDir(temp.path()).mkdir("gt3r");
    qputenv("GT3R_DATA_DIR", temp.filePath("gt3r").toUtf8());
    if (!QDir(temp.path()).mkdir("mods") ||
        gameProfile(QStringLiteral("gt4r")).modsDirectory() != temp.filePath("mods")) {
        qCritical() << "Failed to detect the GT4R profile override.";
        return 1;
    }

    const QByteArray payload = QByteArray::fromBase64(
        "UEsDBBQAAAAAAGx6g109BJ+xGgAAABoAAAAUAAAAZGVza3RvcC10ZXN0L21vZC5pbmlbbW9kXQpuYW1lID0gRGVza3RvcCB0ZXN0ClBLAwQUAAAAAABseoNdPyIOthIAAAASAAAAGgAAAGRlc2t0b3AtdGVzdC9maWxlcy9leGFtcGxldGVzdCBhcmNoaXZlIGJ5dGVzUEsBAhQDFAAAAAAAbHqDXT0En7EaAAAAGgAAABQAAAAAAAAAAAAAAIABAAAAAGRlc2t0b3AtdGVzdC9tb2QuaW5pUEsBAhQDFAAAAAAAbHqDXT8iDrYSAAAAEgAAABoAAAAAAAAAAAAAAIABTAAAAGRlc2t0b3AtdGVzdC9maWxlcy9leGFtcGxlUEsFBgAAAAACAAIAigAAAJYAAAAAAA==");
    const QByteArray digest = QCryptographicHash::hash(payload, QCryptographicHash::Sha256).toHex();
    QImage picture(40, 20, QImage::Format_RGB32);
    picture.fill(QColor(QStringLiteral("#4285ff")));
    QByteArray screenshot;
    QBuffer pictureBuffer(&screenshot);
    if (!pictureBuffer.open(QIODevice::WriteOnly) || !picture.save(&pictureBuffer, "JPEG")) {
        qCritical() << "Could not generate a JPEG for the screenshot test.";
        return 1;
    }
    const QByteArray catalog = "[{\"id\":1,\"size_bytes\":" + QByteArray::number(payload.size()) +
        ",\"sha256\":\"" + digest +
        "\",\"name\":\"Desktop test\",\"slug\":\"desktop-test\",\"game\":\"gt4r\",\"category\":\"cars\",\"version\":\"1.0\"}]";
    QTcpServer server, bucket;
    bool corrupt = false;
    bool filtered = false;
    if (!server.listen(QHostAddress::LocalHost, 0) || !bucket.listen(QHostAddress::LocalHost, 0)) {
        qCritical() << server.errorString();
        return 1;
    }
    QObject::connect(&server, &QTcpServer::newConnection, [&] {
        auto *socket = server.nextPendingConnection();
        QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        QObject::connect(socket, &QTcpSocket::readyRead, socket, [&, socket, request = QByteArray()]() mutable {
            request += socket->readAll();
            if (!request.contains("\r\n\r\n"))
                return;
            QByteArray content;
            if (request.startsWith("GET /api/v1/mods?")) {
                content = catalog;
                filtered = request.contains("category=cars");
            } else if (request.startsWith("GET /api/v1/mods/gt4r/desktop-test")) {
                content = "{\"description\":\"Native mod details\",\"username\":\"author\",\"versions\":["
                    "{\"id\":1,\"version\":\"1.0\",\"size_bytes\":" + QByteArray::number(payload.size()) +
                    ",\"sha256\":\"" + digest + "\",\"changelog\":\"Initial release\",\"license\":\"MIT\",\"has_screenshot\":true},"
                    "{\"id\":2,\"version\":\"0.9\",\"changelog\":\"Beta release\"}]}";
            } else if (request.startsWith("GET /api/v1/versions/1/screenshot")) {
                content = screenshot;
            } else if (request.startsWith("GET /api/v1/versions/1/download?direct=1 ")) {
                // (another port is another origin, as R2 is)
                socket->write("HTTP/1.1 302 Found\r\nConnection: close\r\nContent-Length: 5\r\nLocation: http://127.0.0.1:" +
                    QByteArray::number(bucket.serverPort()) + "/mods/1.zip?signature=a%2Fb\r\n\r\nFound");
                socket->disconnectFromHost();
                return;
            }
            socket->write("HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: " +
                QByteArray::number(content.size()) + "\r\n\r\n" + content);
            socket->disconnectFromHost();
        });
    });
    QObject::connect(&bucket, &QTcpServer::newConnection, [&] {
        auto *socket = bucket.nextPendingConnection();
        QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        QObject::connect(socket, &QTcpSocket::readyRead, socket, [&, socket, request = QByteArray()]() mutable {
            request += socket->readAll();
            if (!request.contains("\r\n\r\n"))
                return;
            QByteArray content;
            if (request.startsWith("GET /mods/1.zip?signature=a%2Fb ")) {
                content = payload;
                if (corrupt)
                    content[0] = 'X';
            }
            socket->write("HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: " +
                QByteArray::number(content.size()) + "\r\n\r\n" + content);
            socket->disconnectFromHost();
        });
    });

    auto window = createMainWindow(QUrl(QStringLiteral("http://127.0.0.1:%1").arg(server.serverPort())));
    window->show();
    auto *list = window->findChild<QListWidget *>(QStringLiteral("catalog"));
    if (!waitFor([&] { return list && list->count() == 1; })) {
        qCritical() << "Catalog entry did not appear.";
        return 1;
    }

    auto *details = window->findChild<QPlainTextEdit *>(QStringLiteral("modDetails"));
    auto *versions = window->findChild<QComboBox *>(QStringLiteral("modVersions"));
    if (!waitFor([&] {
        return details && versions && versions->count() == 2 &&
            details->toPlainText().contains(QStringLiteral("Native mod details")) &&
            details->toPlainText().contains(QStringLiteral("Initial release")) &&
            details->toPlainText().contains(QStringLiteral("License: MIT"));
    })) {
        qCritical() << "Mod details and release history did not load inside the client.";
        return 1;
    }
    auto *image = window->findChild<QLabel *>(QStringLiteral("screenshot"));
    if (!waitFor([&] { return image && !image->pixmap().isNull(); })) {
        qCritical() << "The release screenshot did not load.";
        return 1;
    }
    versions->setCurrentIndex(1);
    if (!details->toPlainText().contains(QStringLiteral("Beta release")) || !image->isHidden()) {
        qCritical() << "Changing versions did not update the changelog.";
        return 1;
    }
    versions->setCurrentIndex(0);
    for (auto *sidebar : window->findChildren<QListWidget *>(QStringLiteral("filters"))) {
        if (sidebar->accessibleName() != QStringLiteral("Category filter"))
            continue;
        const auto cars = sidebar->findItems(QStringLiteral("Cars"), Qt::MatchExactly);
        if (!cars.isEmpty())
            sidebar->setCurrentItem(cars.first());
    }
    if (!waitFor([&] { return filtered; })) {
        qCritical() << "Category selection did not request the filtered catalog.";
        return 1;
    }
    if (!waitFor([&] { return versions->count() == 2 && details->toPlainText().contains(QStringLiteral("Initial release")); })) {
        qCritical() << "Mod details did not reload after changing category.";
        return 1;
    }
    QPushButton *download = nullptr;
    for (auto *button : window->findChildren<QPushButton *>()) {
        if (button->text() == QStringLiteral("Download ZIP"))
            download = button;
    }
    if (!download || !download->isEnabled()) {
        qCritical() << "Download is unavailable for a verified catalog entry.";
        return 1;
    }

    const auto selectPath = [&](const QString &path) {
        QTimer timer;
        timer.setSingleShot(true);
        QObject::connect(&timer, &QTimer::timeout, [&] {
            auto *dialog = window->findChild<QFileDialog *>();
            if (!dialog)
                return;
            dialog->setDirectory(QFileInfo(path).absolutePath());
            auto *filename = dialog->findChild<QLineEdit *>(QStringLiteral("fileNameEdit"));
            if (!filename) {
                dialog->reject();
                return;
            }
            filename->setText(QFileInfo(path).fileName());
            QMetaObject::invokeMethod(dialog, "accept");
        });
        timer.start(50);
        download->click();
    };

    const QString good = temp.filePath("verified.zip");
    selectPath(good);
    if (!waitFor([&] { return QFileInfo::exists(good); })) {
        qCritical() << "Verified ZIP was not saved:" << window->statusBar()->currentMessage();
        return 1;
    }
    QFile file(good);
    if (!file.open(QIODevice::ReadOnly) || file.readAll() != payload) {
        qCritical() << "Saved ZIP bytes differ from the server response.";
        return 1;
    }

    corrupt = true;
    const QString bad = temp.filePath("unverified.zip");
    selectPath(bad);
    if (!waitFor([&] { return window->statusBar()->currentMessage().contains("verification"); }) ||
        QFileInfo::exists(bad)) {
        qCritical() << "Corrupt download was not rejected:" << window->statusBar()->currentMessage();
        return 1;
    }
#ifdef TEST_INSTALLER
    corrupt = false;
    auto findButton = [&](const QString &text) -> QPushButton * {
        for (auto *button : window->findChildren<QPushButton *>()) {
            if (button->text() == text)
                return button;
        }
        return nullptr;
    };
    bool readableDialog = false;
    auto clickAndConfirm = [&](QPushButton *button) {
        QTimer::singleShot(50, [&] {
            auto *prompt = window->findChild<QMessageBox *>();
            if (prompt && prompt->button(QMessageBox::Yes)) {
                const QImage surface = prompt->grab().toImage();
                readableDialog = !surface.isNull() && surface.pixelColor(6, surface.height() / 2).lightness() < 90 &&
                    prompt->textInteractionFlags() == Qt::NoTextInteraction;
                prompt->button(QMessageBox::Yes)->click();
            }
        });
        button->click();
    };
    auto *install = findButton(QStringLiteral("Install version"));
    if (!install || !waitFor([&] { return install->isEnabled(); })) {
        qCritical() << "Install action is unavailable.";
        return 1;
    }
    clickAndConfirm(install);
    if (!readableDialog) {
        qCritical() << "The install confirmation did not use the dark dialog theme.";
        return 1;
    }
    const QString installed = temp.filePath(QStringLiteral("mods/desktop-test/files/example"));
    auto *uninstall = findButton(QStringLiteral("Uninstall"));
    if (!uninstall || !waitFor([&] { return QFileInfo::exists(installed) && uninstall->isEnabled(); })) {
        qCritical() << "Installing from the native app failed:" << window->statusBar()->currentMessage();
        return 1;
    }
    QPushButton *installedTab = nullptr;
    for (auto *button : window->findChildren<QPushButton *>(QStringLiteral("navTab")))
        if (button->text() == QStringLiteral("Installed"))
            installedTab = button;
    if (!installedTab) {
        qCritical() << "Installed mods view is missing.";
        return 1;
    }
    installedTab->click();
    if (!waitFor([&] { return list->count() == 1 && uninstall->isEnabled(); })) {
        qCritical() << "The installed mod was not available in the offline view.";
        return 1;
    }
    clickAndConfirm(uninstall);
    if (!waitFor([&] {
        return !QFileInfo::exists(installed) && list->count() == 0 &&
            window->statusBar()->currentMessage() == QStringLiteral("No mods installed by GT Mod Manager.");
    })) {
        qCritical() << "Uninstalling from the native app failed:" << window->statusBar()->currentMessage();
        return 1;
    }

    // GT4 SpecII Revisited with a mods folder of its own: Install asks which game, and each keeps its own copy.
    QDir(temp.path()).mkpath(QStringLiteral("specii/mods"));
    QSettings().setValue(QStringLiteral("modsFolders/specii"), temp.filePath("specii/mods"));
    const QString inSpecii = temp.filePath(QStringLiteral("specii/mods/desktop-test/files/example"));
    QPushButton *modsTab = nullptr;
    for (auto *button : window->findChildren<QPushButton *>(QStringLiteral("navTab")))
        if (button->text() == QStringLiteral("Mods"))
            modsTab = button;
    if (!modsTab) {
        qCritical() << "Mods view is missing.";
        return 1;
    }
    modsTab->click();
    bool asked = false, otherOff = false;
    const auto installFor = [&](const QString &game, const QString &other) {
        asked = false;
        QTimer::singleShot(50, [&, game, other] {
            auto *choice = window->findChild<QDialog *>(QStringLiteral("gameChoice"));
            auto *button = choice ? choice->findChild<QPushButton *>(QStringLiteral("choose-") + game) : nullptr;
            auto *otherButton = choice ? choice->findChild<QPushButton *>(QStringLiteral("choose-") + other) : nullptr;
            asked = button && otherButton;
            otherOff = otherButton && !otherButton->isEnabled();
            // The confirmation follows the choice.
            QTimer::singleShot(100, [&] {
                auto *prompt = window->findChild<QMessageBox *>();
                if (prompt && prompt->button(QMessageBox::Yes))
                    prompt->button(QMessageBox::Yes)->click();
            });
            if (button)
                button->click();
            else if (choice)
                choice->reject();
        });
        install->click();
    };
    if (!waitFor([&] { return install->isEnabled() && versions->count() == 2; })) {
        qCritical() << "Install is unavailable with two GT4 mods folders.";
        return 1;
    }
    installFor(QStringLiteral("specii"), QStringLiteral("gt4r"));
    if (!asked || otherOff || !waitFor([&] { return QFileInfo::exists(inSpecii) && install->isEnabled(); }) || QFileInfo::exists(installed)) {
        qCritical() << "Installing for GT4 SpecII Revisited did not use its own folder:" << window->statusBar()->currentMessage();
        return 1;
    }
    installFor(QStringLiteral("gt4r"), QStringLiteral("specii"));
    if (!asked || !otherOff || !waitFor([&] { return QFileInfo::exists(installed) && install->text() == QStringLiteral("Installed"); }) ||
        install->isEnabled()) {
        qCritical() << "Installing for GT4 Revisited as well failed:" << window->statusBar()->currentMessage();
        return 1;
    }
    installedTab->click();
    if (!waitFor([&] { return list->count() == 2; })) {
        qCritical() << "The Installed view does not show each game's copy.";
        return 1;
    }
    for (int row = 0; row < list->count(); ++row)
        if (list->item(row)->text().contains(QStringLiteral("SpecII")))
            list->setCurrentRow(row);
    if (!list->currentItem()->text().contains(QStringLiteral("SpecII")) || !waitFor([&] { return uninstall->isEnabled(); })) {
        qCritical() << "GT4 SpecII Revisited's copy cannot be managed in the Installed view.";
        return 1;
    }
    clickAndConfirm(uninstall);
    if (!waitFor([&] { return !QFileInfo::exists(inSpecii) && list->count() == 1; }) || !QFileInfo::exists(installed)) {
        qCritical() << "Uninstalling GT4 SpecII Revisited's copy failed:" << window->statusBar()->currentMessage();
        return 1;
    }

    // GT4 R-Spec's mods moved out of the folder it shares with GT4 Revisited.
    QSettings().remove(QStringLiteral("modsFolders/specii"));
    auto *move = window->findChild<QPushButton *>(QStringLiteral("moveRSpecMods"));
    if (!move) {
        qCritical() << "The button that moves GT4 R-Spec's mods is missing.";
        return 1;
    }
    QString told;
    QTimer::singleShot(50, [&] {
        if (auto *box = window->findChild<QMessageBox *>()) {
            told = box->text();
            box->accept();
        }
    });
    move->click();
    if (!told.contains(QStringLiteral("start it once"))) {
        qCritical() << "Moving GT4 R-Spec's mods does not ask for a version that can:" << told;
        return 1;
    }
    if (!writeRSpecMods(temp.filePath(rSpecModsFileName()), QString()).isEmpty() || !QDir(temp.path()).mkdir(QStringLiteral("elsewhere")))
        return 1;
    QTimer::singleShot(50, [&] {
        auto *dialog = window->findChild<QFileDialog *>();
        auto *filename = dialog ? dialog->findChild<QLineEdit *>(QStringLiteral("fileNameEdit")) : nullptr;
        if (!filename)
            return;
        QTimer::singleShot(200, [&] {
            auto *prompt = window->findChild<QMessageBox *>();
            if (prompt && prompt->button(QMessageBox::Yes))
                prompt->button(QMessageBox::Yes)->click();
        });
        dialog->setDirectory(temp.path());
        filename->setText(temp.filePath(QStringLiteral("elsewhere")));
        QMetaObject::invokeMethod(dialog, "accept");
    });
    move->click();
    const QString own = temp.filePath(QStringLiteral("elsewhere/GT4 R-Spec/mods"));
    const QString moved = own + QStringLiteral("/desktop-test/files/example");
    if (!QFileInfo::exists(moved) || !QFileInfo::exists(installed) ||
        gameProfile(QStringLiteral("specii")).modsDirectory() != own || gameProfile(QStringLiteral("gt4r")).modsDirectory() != temp.filePath("mods")) {
        qCritical() << "GT4 R-Spec's mods were not moved:" << window->statusBar()->currentMessage();
        return 1;
    }
    if (!waitFor([&] { return list->count() == 2; })) {
        qCritical() << "The moved mod is not listed for both games.";
        return 1;
    }
    for (int row = 0; row < list->count(); ++row)
        if (list->item(row)->text().contains(QStringLiteral("SpecII")))
            list->setCurrentRow(row);
    if (!waitFor([&] { return uninstall->isEnabled(); })) {
        qCritical() << "The moved mod cannot be managed.";
        return 1;
    }
    clickAndConfirm(uninstall);
    if (!waitFor([&] { return !QFileInfo::exists(moved) && list->count() == 1; }) || !QFileInfo::exists(installed)) {
        qCritical() << "Uninstalling the moved mod failed:" << window->statusBar()->currentMessage();
        return 1;
    }
#endif

}
