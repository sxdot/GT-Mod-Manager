#include "gameprofiles.h"
#include "mainwindow.h"
#include "modupdates.h"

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

#include <tuple>
#include <utility>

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
    QDir(temp.path()).mkpath("tt/mods");
    qputenv("TTR_DATA_DIR", temp.filePath("tt").toUtf8());
    // The two GT4 games share the folder until the test gives SpecII its own: without an answer the app would ask.
    QSettings().setValue(QStringLiteral("games/sharedGt4"), QStringLiteral("gt4r"));
    if (splitInstallKey(QStringLiteral("tt-rspec-honda-cb")) != std::pair{QStringLiteral("tt-rspec"), QStringLiteral("honda-cb")} ||
        splitInstallKey(QStringLiteral("gt4r-a-b")) != std::pair{QStringLiteral("gt4r"), QStringLiteral("a-b")}) {
        qCritical() << "Installer keys are not split by their game.";
        return 1;
    }
    for (const auto &[site, installed, newer] : {std::tuple{"1.1", "1.0", true}, {"1.10", "1.9", true}, {"1.0", "1.0", false}, {"1.0.0", "1.0", false},
             {"1.0", "1.1", false}, {"2.0", "2.0-rc1", true}, {"2.0-rc1", "2.0", false}, {"2.0-rc2", "2.0-rc1", true}, {"v1.2", "1.2", false},
             {"1.0b", "1.0a", true}, {"2026-12-28", "2026-12-9", true}})
        if (newerVersion(QString::fromLatin1(site), QString::fromLatin1(installed)) != newer) {
            qCritical() << "Wrong order of versions:" << site << installed;
            return 1;
        }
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
    QImage secondPicture(20, 40, QImage::Format_RGB32);
    secondPicture.fill(QColor(QStringLiteral("#ff4242")));
    QByteArray secondScreenshot;
    QBuffer secondBuffer(&secondScreenshot);
    if (!secondBuffer.open(QIODevice::WriteOnly) || !secondPicture.save(&secondBuffer, "JPEG")) {
        qCritical() << "Could not generate the second picture.";
        return 1;
    }
    const QByteArray catalog = "[{\"id\":1,\"size_bytes\":" + QByteArray::number(payload.size()) +
        ",\"sha256\":\"" + digest +
        "\",\"name\":\"Desktop test\",\"slug\":\"desktop-test\",\"game\":\"gt4r\",\"category\":\"cars\",\"version\":\"1.0\"}]";
    QTcpServer server;
    bool corrupt = false;
    bool filtered = false;
    bool ttCategory = false;
    bool updated = false; // the site has version 1.1
    if (!server.listen(QHostAddress::LocalHost, 0)) {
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
                if (request.contains("game=tt-rspec")) {
                    content.replace("Desktop test", "Test bike").replace("desktop-test", "test-bike").replace("gt4r", "tt-rspec").replace("cars", "bikes");
                    ttCategory = request.contains("category=bikes");
                }
            } else if (request.startsWith("GET /api/v1/mods/latest ")) {
                content = QByteArray("[{\"game\":\"gt4r\",\"slug\":\"desktop-test\",\"name\":\"Desktop test\",\"category\":\"cars\",\"version\":\"") +
                    (updated ? "1.1" : "1.0") + "\",\"id\":3},{\"game\":\"tt-rspec\",\"slug\":\"test-bike\",\"name\":\"Test bike\",\"category\":\"bikes\",\"version\":\"1.0\",\"id\":1}]";
            } else if (request.startsWith("GET /api/v1/mods/tt-rspec/test-bike")) {
                content = "{\"description\":\"A bike\",\"versions\":[{\"id\":1,\"version\":\"1.0\",\"size_bytes\":" + QByteArray::number(payload.size()) +
                    ",\"sha256\":\"" + digest + "\"}]}";
            } else if (updated && request.startsWith("GET /api/v1/mods/gt4r/desktop-test")) {
                content = "{\"description\":\"Native mod details\",\"versions\":[{\"id\":1,\"version\":\"1.1\",\"size_bytes\":" +
                    QByteArray::number(payload.size()) + ",\"sha256\":\"" + digest + "\",\"changelog\":\"Faster\"},{\"id\":2,\"version\":\"1.0\"}]}";
            } else if (request.startsWith("GET /api/v1/mods/gt4r/desktop-test")) {
                content = "{\"description\":\"Native mod details\",\"username\":\"author\",\"versions\":["
                    "{\"id\":1,\"version\":\"1.0\",\"size_bytes\":" + QByteArray::number(payload.size()) +
                    ",\"sha256\":\"" + digest + "\",\"changelog\":\"Initial release\",\"license\":\"MIT\",\"has_screenshot\":true,\"pictures\":2},"
                    "{\"id\":2,\"version\":\"0.9\",\"changelog\":\"Beta release\"}]}";
            } else if (request.startsWith("GET /api/v1/versions/1/screenshot?picture=2 ")) {
                content = secondScreenshot;
            } else if (request.startsWith("GET /api/v1/versions/1/screenshot ")) {
                content = screenshot;
            } else if (request.startsWith("GET /api/v1/versions/1/download")) {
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
    // The first picture is wide and the second tall.
    auto *pictureCount = window->findChild<QLabel *>(QStringLiteral("pictureCount"));
    auto *nextPicture = window->findChild<QPushButton *>(QStringLiteral("nextPicture"));
    auto *previousPicture = window->findChild<QPushButton *>(QStringLiteral("previousPicture"));
    const auto shows = [&](const QString &count, bool tall) {
        return waitFor([&] {
            const QSize size = image->pixmap().size();
            return pictureCount->text() == count && !size.isEmpty() && (size.height() > size.width()) == tall;
        });
    };
    if (!pictureCount || !nextPicture || !previousPicture || !shows(QStringLiteral("1 / 2"), false)) {
        qCritical() << "The first of two pictures is not shown.";
        return 1;
    }
    nextPicture->click();
    if (!shows(QStringLiteral("2 / 2"), true)) {
        qCritical() << "The next picture did not load.";
        return 1;
    }
    nextPicture->click();
    if (!shows(QStringLiteral("1 / 2"), false)) {
        qCritical() << "The pictures do not go around.";
        return 1;
    }
    previousPicture->click();
    if (!shows(QStringLiteral("2 / 2"), true)) {
        qCritical() << "The previous picture is not shown.";
        return 1;
    }
    versions->setCurrentIndex(1);
    if (!details->toPlainText().contains(QStringLiteral("Beta release")) || !image->isHidden() || !pictureCount->isHidden() || nextPicture->isVisible()) {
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

    // A newer version on the site: the app says so, and updates the mod.
    const auto shoot = [&](const QString &name) {
        if (const QString dir = qEnvironmentVariable("GTMM_SCREENSHOT_DIR"); !dir.isEmpty())
            window->grab().save(dir + u'/' + name);
    };
    updated = true;
    modsTab->click();
    findButton(QStringLiteral("Refresh catalog"))->click();
    auto *notice = window->findChild<QPushButton *>(QStringLiteral("updateNotice"));
    if (!notice || !waitFor([&] { return notice->isVisible() && installedTab->text() == QStringLiteral("Installed (1)"); }) ||
        !notice->text().contains(QStringLiteral("Desktop test 1.1"))) {
        qCritical() << "A newer version was not announced:" << (notice ? notice->text() : QString()) << installedTab->text();
        return 1;
    }
    shoot(QStringLiteral("update-notice.png"));
    notice->click();
    if (!waitFor([&] { return list->count() == 1 && list->item(0)->text().contains(QStringLiteral("Update available: 1.1")) &&
            install->isEnabled() && install->text() == QStringLiteral("Update to 1.1"); }) || notice->isVisible()) {
        qCritical() << "The update is not offered in the Installed view:" << install->text();
        return 1;
    }
    shoot(QStringLiteral("update-installed.png"));
    auto *updateAll = window->findChild<QPushButton *>(QStringLiteral("updateAll"));
    if (!updateAll || !updateAll->isVisible() || !updateAll->isEnabled()) {
        qCritical() << "Update all is not available.";
        return 1;
    }
    clickAndConfirm(updateAll);
    if (!waitFor([&] { return installedTab->text() == QStringLiteral("Installed") && list->count() == 1 &&
            list->item(0)->text().contains(QStringLiteral("1.1")) && !list->item(0)->text().contains(QStringLiteral("Update")); }) || updateAll->isVisible()) {
        qCritical() << "Update all did not update the mod:" << window->statusBar()->currentMessage() << installedTab->text();
        return 1;
    }

    // Tourist Trophy: R-Spec: its own categories, and its own mods folder.
    modsTab->click();
    QListWidget *games = nullptr, *categories = nullptr;
    for (auto *sidebar : window->findChildren<QListWidget *>(QStringLiteral("filters")))
        (sidebar->accessibleName() == QStringLiteral("Category filter") ? categories : games) = sidebar;
    games->setCurrentItem(games->findItems(QStringLiteral("Tourist Trophy: R-Spec"), Qt::MatchExactly).value(0));
    if (!waitFor([&] { return categories->count() == 4 && list->count() == 1 && list->item(0)->text().startsWith(QStringLiteral("Test bike")); })) {
        qCritical() << "Tourist Trophy's mods or categories are not shown:" << categories->count() << list->count();
        return 1;
    }
    const auto bikes = categories->findItems(QStringLiteral("Bikes"), Qt::MatchExactly);
    if (!bikes.isEmpty())
        categories->setCurrentItem(bikes.first());
    if (!waitFor([&] { return ttCategory && install->isEnabled() && list->count() == 1; })) {
        qCritical() << "Choosing Bikes did not show them.";
        return 1;
    }
    shoot(QStringLiteral("tourist-trophy.png"));
    clickAndConfirm(install);
    if (!waitFor([&] { return QFileInfo::exists(temp.filePath(QStringLiteral("tt/mods/desktop-test/files/example"))) && uninstall->isEnabled(); })) {
        qCritical() << "Installing for Tourist Trophy failed:" << window->statusBar()->currentMessage();
        return 1;
    }
    installedTab->click();
    if (!waitFor([&] { return list->count() == 1 && list->item(0)->text().contains(QStringLiteral("Test bike")) &&
            list->item(0)->text().contains(QStringLiteral("Tourist Trophy: R-Spec")) && uninstall->isEnabled(); })) {
        qCritical() << "The Tourist Trophy mod is not in the Installed view.";
        return 1;
    }
    clickAndConfirm(uninstall);
    if (!waitFor([&] { return !QFileInfo::exists(temp.filePath(QStringLiteral("tt/mods/desktop-test"))) && list->count() == 0; })) {
        qCritical() << "Uninstalling from Tourist Trophy failed:" << window->statusBar()->currentMessage();
        return 1;
    }
    modsTab->click();
    games->setCurrentRow(0);
    if (!waitFor([&] { return categories->count() > 6; })) {
        qCritical() << "The Gran Turismo categories did not come back.";
        return 1;
    }
    for (auto *button : window->findChildren<QPushButton *>(QStringLiteral("navTab")))
        if (button->text() == QStringLiteral("More"))
            button->click();
    QCoreApplication::processEvents();
    shoot(QStringLiteral("more.png"));
#endif

}
