#include "accountpanel.h"
#include "uploadbody.h"

#include <QHash>
#include <QComboBox>
#include <QApplication>
#include <QDialog>
#include <QDebug>
#include <QFile>
#include <QJsonDocument>
#include <QLabel>
#include <QImage>
#include <QLineEdit>
#include <QListWidget>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QTcpServer>
#include <QTcpSocket>
#include <QTemporaryDir>
#include <QTimer>
#include <QUrl>
#include <memory>
#include <cstdio>

// Entirely local: no website credentials, submissions or user profiles are used.
int main(int argc, char **argv) {
    qInstallMessageHandler([](QtMsgType, const QMessageLogContext &, const QString &message) {
        const QByteArray line = message.toUtf8() + '\n';
        std::fwrite(line.constData(), 1, size_t(line.size()), stderr);
        const QString path = qEnvironmentVariable("GTMM_TEST_LOG");
        if (!path.isEmpty()) { QFile log(path); if (log.open(QIODevice::WriteOnly | QIODevice::Append)) log.write(line); }
    });
    QApplication app(argc, argv);
    QCoreApplication::setApplicationVersion(QStringLiteral("test-version"));
    QTemporaryDir temp;
    const QString zipPath = temp.filePath(QStringLiteral("car.zip"));
    const QByteArray zip("PK\003\004fixture zip bytes");
    QFile file(zipPath);
    if (!file.open(QIODevice::WriteOnly) || file.write(zip) != zip.size()) return 1;
    file.close();
    QByteArray pictureBytes, pictureLengths;
    QStringList picturePaths;
    for (int width : {20, 30}) {
        const QString path = temp.filePath(QStringLiteral("picture%1.png").arg(width));
        QImage image(width, 10, QImage::Format_RGB32);
        image.fill(Qt::blue);
        QFile saved(path);
        if (!image.save(path) || !saved.open(QIODevice::ReadOnly)) return 1;
        const QByteArray data = saved.readAll();
        pictureLengths += (pictureLengths.isEmpty() ? "" : ",") + QByteArray::number(data.size());
        pictureBytes += data;
        picturePaths += path;
    }
    // Exercise prefix/archive boundaries, rewinds and EOF without a network.
    UploadBody body(QByteArrayLiteral("metadata"), zipPath);
    if (!body.start() || body.read(3) != "met" || body.readAll() != QByteArray("adata") + zip ||
        !body.seek(6) || body.read(5) != QByteArray("ta") + zip.left(3) || !body.seek(0) ||
        body.readAll() != QByteArray("metadata") + zip || !body.atEnd()) return 2;

    QTcpServer server;
    if (!server.listen(QHostAddress::LocalHost)) return 3;
    bool loggedIn = false, uploadReceived = false, logoutReceived = false, failed = false;
    QObject::connect(&server, &QTcpServer::newConnection, &server, [&] {
        auto *socket = server.nextPendingConnection();
        auto input = std::make_shared<QByteArray>();
        QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        QObject::connect(socket, &QTcpSocket::readyRead, socket, [&, socket, input] {
            input->append(socket->readAll());
            const int end = input->indexOf("\r\n\r\n");
            if (end < 0) return;
            const QByteArray headers = input->left(end);
            qint64 length = 0;
            for (const auto &line : headers.split('\n'))
                if (line.toLower().startsWith("content-length:")) length = line.mid(15).trimmed().toLongLong();
            if (input->size() < end + 4 + length) return;
            const auto payload = input->mid(end + 4, length);
            QByteArray response, extra;
            int code = 200;
            const auto first = headers.split('\n').first();
            if (first.startsWith("POST /api/v1/auth/login ")) {
                const auto credentials = QJsonDocument::fromJson(payload).object();
                if (credentials.value("identifier").toString() != "fixture" || credentials.value("password").toString() != "fixture-pass") failed = true;
                loggedIn = true;
                extra = "Set-Cookie: fixture_session=local; Path=/; HttpOnly\r\n";
                response = R"({"user":{"username":"fixture","role":"contributor"}})";
            } else if (first.startsWith("GET /api/v1/auth/me ")) {
                if (!loggedIn || !headers.contains("fixture_session=local")) failed = true;
                response = R"({"username":"fixture","role":"contributor"})";
            } else if (first.startsWith("GET /api/v1/mods/upload ")) {
                response = R"({"max_archive_bytes":8388608,"max_screenshot_bytes":4194304,"max_screenshots":5})";
            } else if (first.startsWith("GET /api/v1/categories ")) {
                response = R"([{"slug":"cars","label":"Cars","active":true,"games":["gt3r","gt4r"]},{"slug":"old","label":"Old","active":false,"games":["gt3r","gt4r"]},{"slug":"tracks","label":"Tracks","active":true,"games":["gt3r","gt4r","tt-rspec"]},{"slug":"bikes","label":"Bikes","active":true,"games":["tt-rspec"]}])";
            } else if (first.startsWith("POST /api/v1/mods/upload ")) {
                qint64 metaLength = 0;
                for (const auto &line : headers.split('\n'))
                    if (line.toLower().startsWith("x-gtmods-metadata-length:")) metaLength = line.mid(line.indexOf(':') + 1).trimmed().toLongLong();
                const auto meta = QJsonDocument::fromJson(payload.left(metaLength)).object();
                if (!headers.contains("fixture_session=local") || !headers.toLower().contains("x-gtmods-upload: 1") ||
                    !headers.contains("application/vnd.gtmods.upload") || meta.value("name").toString() != "Fixture car" ||
                    meta.value("slug").toString() != "fixture-car" || meta.value("category").toString() != "cars" ||
                    meta.value("version").toString() != "1.0" || payload.mid(metaLength) != pictureBytes + zip ||
                    !headers.toLower().contains("x-gtmods-screenshot-length: " + pictureLengths + "\r")) failed = true;
                if (failed) qCritical() << "Upload framing failed:" << headers << meta << payload.size() - metaLength;
                uploadReceived = true; code = 201; response = R"({"status":"pending"})";
            } else if (first.startsWith("POST /api/v1/auth/logout ")) {
                loggedIn = false; logoutReceived = true; response = "{}";
            } else { failed = true; code = 404; response = R"({"error":"Unexpected request"})"; }
            socket->write("HTTP/1.1 " + QByteArray::number(code) + " OK\r\nContent-Type: application/json\r\nConnection: close\r\n" + extra +
                "Content-Length: " + QByteArray::number(response.size()) + "\r\n\r\n" + response);
            socket->disconnectFromHost();
        });
    });
    QWidget parent;
    AccountPanel account(QUrl(QStringLiteral("http://127.0.0.1:%1").arg(server.serverPort())));
    auto stats = [](const QHash<QString, QLabel *> &counts) { for (auto *count : counts) count->setText("2"); };
    const QString shotDir = qEnvironmentVariable("GTMM_SCREENSHOT_DIR");
    QTimer driver;
    int steps = 0;
    QObject::connect(&driver, &QTimer::timeout, &parent, [&] {
        auto *settings = parent.findChild<QDialog *>(QStringLiteral("settingsDialog"));
        if (settings && !loggedIn) {
            if (!shotDir.isEmpty()) settings->grab().save(shotDir + QStringLiteral("/settings.png"));
            settings->findChild<QLineEdit *>(QStringLiteral("loginIdentifier"))->setText("fixture");
            settings->findChild<QLineEdit *>(QStringLiteral("loginPassword"))->setText("fixture-pass");
            auto *login = settings->findChild<QPushButton *>(QStringLiteral("loginSubmit"));
            if (login->isEnabled()) login->click();
        }
        auto *upload = parent.findChild<QDialog *>(QStringLiteral("uploadDialog"));
        if (upload) {
            auto *submit = upload->findChild<QPushButton *>(QStringLiteral("uploadSubmit"));
            if (submit->isEnabled() && !uploadReceived) {
                upload->findChild<QLineEdit *>(QStringLiteral("uploadName"))->setText("Fixture car");
                upload->findChild<QLineEdit *>(QStringLiteral("uploadSlug"))->setText("fixture-car");
                upload->findChild<QLineEdit *>(QStringLiteral("uploadVersion"))->setText("1.0");
                upload->findChild<QLineEdit *>(QStringLiteral("uploadArchive"))->setText(zipPath);
                // Each game has categories of its own.
                auto *game = upload->findChild<QComboBox *>(QStringLiteral("uploadGame"));
                auto *category = upload->findChild<QComboBox *>(QStringLiteral("uploadCategory"));
                const auto categories = [category] {
                    QStringList slugs;
                    for (int i = 0; i < category->count(); ++i) slugs.append(category->itemData(i).toString());
                    return slugs.join(u' ');
                };
                game->setCurrentIndex(game->findData(QStringLiteral("tt-rspec")));
                if (categories() != QStringLiteral("tracks bikes") || category->currentData() != QStringLiteral("bikes") ||
                    upload->findChild<QComboBox *>(QStringLiteral("uploadFormat"))->isVisibleTo(upload)) {
                    qCritical() << "Tourist Trophy's categories are wrong:" << categories(); failed = true;
                }
                if (!shotDir.isEmpty()) upload->grab().save(shotDir + QStringLiteral("/upload-tt.png"));
                game->setCurrentIndex(0);
                if (categories() != QStringLiteral("cars tracks") || category->currentData() != QStringLiteral("cars")) {
                    qCritical() << "GT3 Revisited's categories are wrong:" << categories(); failed = true;
                }
                auto *pictures = upload->findChild<QListWidget *>(QStringLiteral("uploadPictures"));
                pictures->clear();
                for (const auto &path : picturePaths)
                    (new QListWidgetItem(path, pictures))->setData(Qt::UserRole, path);
                if (!shotDir.isEmpty()) upload->grab().save(shotDir + QStringLiteral("/upload.png"));
                submit->click();
            }
            if (upload->findChild<QLabel *>(QStringLiteral("uploadStatus"))->text().startsWith("Submitted for administrator approval")) upload->reject();
        }
        if (++steps > 200) { qCritical() << "Timed out:" << (upload ? upload->findChild<QLabel *>(QStringLiteral("uploadStatus"))->text() : QStringLiteral("login")); failed = true; if (auto *modal = qobject_cast<QDialog *>(QApplication::activeModalWidget())) modal->reject(); }
    });
    driver.start(30);
    account.showUpload(&parent, stats);
    driver.stop();
    if (failed || !uploadReceived) { qCritical() << "Account test failed:" << "server validation" << failed << "upload received" << uploadReceived; return 4; }
    QTimer logoutDriver;
    QObject::connect(&logoutDriver, &QTimer::timeout, &parent, [&] {
        auto *settings = parent.findChild<QDialog *>(QStringLiteral("settingsDialog"));
        if (!settings) return;
        auto *logout = settings->findChild<QPushButton *>(QStringLiteral("logoutSubmit"));
        if (loggedIn && logout->isEnabled()) logout->click();
        if (logoutReceived) settings->reject();
    });
    logoutDriver.start(30);
    QTimer::singleShot(6000, &parent, [&] { if (!logoutReceived) { failed = true; if (auto *d = qobject_cast<QDialog *>(QApplication::activeModalWidget())) d->reject(); } });
    account.showSettings(&parent, stats);
    return failed || !logoutReceived ? 5 : 0;
}
