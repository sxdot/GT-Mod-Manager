#include "accountpanel.h"
#include "uploadbody.h"
#include "theme.h"

#include <QBuffer>
#include <QByteArrayList>
#include <QComboBox>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFileInfo>
#include <QFormLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QImageReader>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QNetworkCookieJar>
#include <QNetworkReply>
#include <QPlainTextEdit>
#include <QPointer>
#include <QProgressBar>
#include <QPushButton>
#include <QRegularExpression>
#include <QScrollArea>
#include <QScroller>
#include <QSettings>
#include <QTimer>
#include <QVBoxLayout>
#include <memory>

namespace {
constexpr qint64 archiveLimit = 8LL << 30;
constexpr qint64 screenshotLimit = 4LL << 20;
constexpr qint64 responseLimit = 256LL << 10;

// Reads a picture to upload. Returns what is wrong with it, or nothing.
QString readPicture(const QString &path, qint64 limit, QByteArray &data, QImage *preview = nullptr) {
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly) || file.size() < 1 || file.size() > limit)
        return QStringLiteral("Choose readable JPEG or PNG pictures within the server's size limit.");
    data = file.read(limit + 1);
    if (data.size() != file.size()) return QStringLiteral("Could not read the complete picture.");
    QBuffer buffer(&data); buffer.open(QIODevice::ReadOnly);
    QImageReader reader(&buffer);
    const QSize size = reader.size();
    if ((reader.format() != "jpeg" && reader.format() != "png") || size.width() < 1 || size.height() < 1 || size.width() > 4096 || size.height() > 4096 || qint64(size.width()) * size.height() > 4096LL * 2160)
        return QStringLiteral("Choose JPEG or PNG pictures up to 4096 pixels per side and 8.8 megapixels.");
    if (preview) {
        reader.setScaledSize(size.scaled(QSize(120, 68), Qt::KeepAspectRatio).expandedTo(QSize(1, 1)));
        *preview = reader.read();
        if (preview->isNull()) return QStringLiteral("Could not read the picture.");
    }
    return {};
}

QLabel *message(const QString &text, QWidget *parent) {
    auto *label = new QLabel(text, parent);
    label->setTextFormat(Qt::PlainText);
    label->setWordWrap(true);
    return label;
}

// Both panels scroll on small phones, including while the keyboard is visible.
QWidget *scrollContents(QDialog &dialog, QVBoxLayout *layout) {
    dialog.setStyleSheet(desktopTheme() + QStringLiteral(
        "QScrollArea, QWidget#settingsContents { background: #151922; color: #edf0f7; }"
        "QScrollArea { border: none; }"
        "QGroupBox { color: #edf0f7; border: 1px solid #344d70; border-radius: 6px; margin-top: 12px; padding-top: 10px; }"
        "QGroupBox::title { subcontrol-origin: margin; left: 10px; padding: 0 4px; }"));
    auto *scroll = new QScrollArea(&dialog);
    scroll->setWidgetResizable(true);
    auto *content = new QWidget(scroll);
    content->setObjectName(QStringLiteral("settingsContents"));
    scroll->setWidget(content);
    layout->addWidget(scroll, 1);
#ifdef Q_OS_ANDROID
    dialog.setWindowState(Qt::WindowMaximized);
    // A finger drags the page (Qt's widgets otherwise scroll only by their scroll bars).
    QScroller::grabGesture(scroll->viewport(), QScroller::LeftMouseButtonGesture);
#endif
    return content;
}

QPushButton *linkButton(const QString &title, const QUrl &url, QWidget *parent) {
    auto *button = new QPushButton(title, parent);
    button->setToolTip(url.toDisplayString());
    QObject::connect(button, &QPushButton::clicked, button, [url] { QDesktopServices::openUrl(url); });
    return button;
}

// The three ways to support the app, as in Settings and the support notice.
void addSupportLinks(QVBoxLayout *layout, QWidget *parent) {
    // PayPal, Cash App, Venmo, then BuyMeACoffee, as on gtmods.site, each in its own brand colour.
    const auto add = [layout, parent](const QString &title, const char *url, const char *style) {
        auto *button = linkButton(title, QUrl(QString::fromLatin1(url)), parent);
        button->setStyleSheet(QString::fromLatin1(style));
        layout->addWidget(button);
    };
    add(QStringLiteral("PayPal"), "https://www.paypal.com/paypalme/sxdot",
        "QPushButton { background: #003087; border-color: #002569; color: #ffffff; font-weight: bold; }"
        "QPushButton:hover { background: #0a3d9e; }");
    add(QStringLiteral("Cash App"), "https://cash.app/$DylanHarkleroad4",
        "QPushButton { background: #00d632; border-color: #00b82b; color: #ffffff; font-weight: bold; }"
        "QPushButton:hover { background: #12e544; }");
    add(QStringLiteral("Venmo"), "https://venmo.com/u/DHarkleroad",
        "QPushButton { background: #008cff; border-color: #0074d4; color: #ffffff; font-weight: bold; }"
        "QPushButton:hover { background: #1f9bff; }");
    add(QStringLiteral("BuyMeACoffee"), "https://www.buymeacoffee.com/sxdot",
        "QPushButton { background: #ffdd00; border-color: #e0c200; color: #151515; font-weight: bold; }"
        "QPushButton:hover { background: #ffe433; }");
}
}

void showSupportNoticeOnce(QWidget *parent) {
    const QString version = QCoreApplication::applicationVersion();
    QSettings settings;
    if (version.isEmpty() || settings.value(QStringLiteral("support/noticeShownFor")).toString() == version)
        return;
    settings.setValue(QStringLiteral("support/noticeShownFor"), version);
    QDialog dialog(parent);
    dialog.setObjectName(QStringLiteral("supportNotice"));
    dialog.setWindowTitle(QStringLiteral("Support GT Mod Manager"));
    dialog.setStyleSheet(desktopTheme());
    auto *layout = new QVBoxLayout(&dialog);
    layout->setSpacing(10);
    layout->addWidget(message(QStringLiteral("The GT Mod Manager app, its mod repository and gtmods.site depend on donations and "
                                             "sponsorship to keep running. They pay for hosting and for continued development."), &dialog));
    layout->addWidget(message(QStringLiteral("If the app is useful to you, please consider supporting it:"), &dialog));
    addSupportLinks(layout, &dialog);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close, &dialog);
    buttons->button(QDialogButtonBox::Close)->setText(QStringLiteral("Not now"));
    QObject::connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    layout->addWidget(buttons);
    // Wrapped text: the notice fits a phone screen.
    dialog.setMaximumWidth(parent && parent->width() < 600 ? parent->width() - 24 : 520);
    dialog.setMinimumWidth(qMin(420, parent ? parent->width() - 24 : 420));
    dialog.exec();
}

AccountPanel::AccountPanel(const QUrl &origin, QObject *parent)
    : QObject(parent), origin_(origin) {}

QNetworkRequest AccountPanel::request(const QString &path) const {
    QUrl url = origin_;
    url.setPath(path);
    QNetworkRequest req(url);
    // Never forward a password or a mod submission through a redirect.
    req.setAttribute(QNetworkRequest::RedirectPolicyAttribute, QNetworkRequest::ManualRedirectPolicy);
    req.setTransferTimeout(60000);
    req.setRawHeader("Accept", "application/json");
    return req;
}

void AccountPanel::readJson(QNetworkReply *reply, QObject *context, Result completion) {
    auto bytes = std::make_shared<QByteArray>();
    auto oversized = std::make_shared<bool>(false);
    reply->setReadBufferSize(responseLimit + 1);
    connect(reply, &QIODevice::readyRead, reply, [reply, bytes, oversized] {
        bytes->append(reply->read(responseLimit + 1 - bytes->size()));
        if (bytes->size() > responseLimit) { *oversized = true; reply->abort(); }
    });
    connect(context, &QObject::destroyed, reply, [reply] { reply->abort(); });
    connect(reply, &QNetworkReply::finished, context, [this, reply, bytes, oversized, completion] {
        bytes->append(reply->read(responseLimit + 1 - bytes->size()));
        const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const auto doc = QJsonDocument::fromJson(*bytes);
        QString error;
        if (*oversized || bytes->size() > responseLimit) error = QStringLiteral("The server response is too large.");
        else if (status >= 300 && status < 400) error = QStringLiteral("The repository redirected this request. Please use the website or check the repository address.");
        else if (status < 200 || status >= 300 || reply->error() != QNetworkReply::NoError)
            error = doc.object().value(QStringLiteral("error")).toString(reply->errorString());
        else if (doc.isNull()) error = QStringLiteral("The server returned an invalid response.");
        if (status == 401) { username_.clear(); role_.clear(); }
        completion(status, doc.isArray() ? QJsonObject{{QStringLiteral("items"), doc.array()}} : doc.object(), error);
    });
    connect(reply, &QNetworkReply::finished, reply, &QObject::deleteLater);
}

void AccountPanel::json(const QString &path, QObject *context, Result completion, const QByteArray &body, bool post) {
    auto req = request(path);
    req.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));
    readJson(post ? network_.post(req, body) : network_.get(req), context, std::move(completion));
}

bool AccountPanel::showSettings(QWidget *parent, const Stats &stats, bool forUpload, bool showSupport) {
    QDialog dialog(parent);
    dialog.setObjectName(QStringLiteral("settingsDialog"));
    dialog.setWindowTitle(QStringLiteral("Settings"));
    dialog.resize(520, 660);
    auto *outer = new QVBoxLayout(&dialog);
    auto *content = scrollContents(dialog, outer);
    auto *layout = new QVBoxLayout(content);
    auto *account = new QGroupBox(QStringLiteral("Website account"), content);
    auto *form = new QVBoxLayout(account);
    auto *status = message(username_.isEmpty() ? QStringLiteral("Log in with your gtmods.site username or email and password.") :
        QStringLiteral("Logged in as %1").arg(username_), account);
    status->setObjectName(QStringLiteral("accountStatus"));
    form->addWidget(status);
    auto *credentials = new QWidget(account);
    auto *fields = new QFormLayout(credentials);
    auto *identifier = new QLineEdit(credentials);
    identifier->setObjectName(QStringLiteral("loginIdentifier"));
    identifier->setMaxLength(254);
    auto *password = new QLineEdit(credentials);
    password->setObjectName(QStringLiteral("loginPassword"));
    password->setEchoMode(QLineEdit::Password);
    password->setMaxLength(128);
    fields->addRow(QStringLiteral("Username or email"), identifier);
    fields->addRow(QStringLiteral("Password"), password);
    auto *login = new QPushButton(QStringLiteral("Log in"), credentials);
    login->setObjectName(QStringLiteral("loginSubmit"));
    fields->addRow(login);
    form->addWidget(credentials);
    auto *logout = new QPushButton(QStringLiteral("Log out"), account);
    logout->setObjectName(QStringLiteral("logoutSubmit"));
    form->addWidget(logout);
    form->addWidget(message(QStringLiteral("Your password is never saved. Login lasts until you log out or close the app."), account));
    credentials->setVisible(username_.isEmpty());
    logout->setVisible(!username_.isEmpty());
    layout->addWidget(account);

    auto *installed = new QGroupBox(QStringLiteral("Installed mods"), content);
    auto *counts = new QFormLayout(installed);
    auto *gt3 = message(QStringLiteral("Loading…"), installed);
    auto *gt4 = message(QStringLiteral("Loading…"), installed);
    gt3->setObjectName(QStringLiteral("gt3InstalledCount"));
    gt4->setObjectName(QStringLiteral("gt4InstalledCount"));
    counts->addRow(QStringLiteral("GT3 Revisited"), gt3);
    counts->addRow(QStringLiteral("GT4 Revisited"), gt4);
    auto *tt = message(QStringLiteral("Loading…"), installed);
    tt->setObjectName(QStringLiteral("ttInstalledCount"));
    counts->addRow(QStringLiteral("Tourist Trophy: R-Spec"), tt);
    counts->addRow(message(QStringLiteral("Counts show mods managed by this app."), installed));
    layout->addWidget(installed);
    stats({{QStringLiteral("gt3r"), gt3}, {QStringLiteral("gt4r"), gt4}, {QStringLiteral("tt-rspec"), tt}});

    auto *about = new QGroupBox(QStringLiteral("About && support"), content);
    auto *support = new QVBoxLayout(about);
    support->addWidget(message(QStringLiteral("GT Mod Manager %1").arg(QCoreApplication::applicationVersion()), about));
    support->addWidget(message(QStringLiteral("Made by Dylan Harkleroad aka sxdot."), about));
    support->addWidget(linkButton(QStringLiteral("Visit gtmods.site"), QUrl(QStringLiteral("https://gtmods.site")), about));
    support->addWidget(message(QStringLiteral("Support the app and its hosting"), about));
    addSupportLinks(support, about);
    layout->addWidget(about);
    if (showSupport) {
        // Opened from Support This App: start at the support links.
        auto *scroll = dialog.findChild<QScrollArea *>();
        QTimer::singleShot(0, &dialog, [scroll, about] { scroll->ensureWidgetVisible(about, 0, 0); });
    }
    layout->addStretch();
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close, &dialog);
    outer->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    if (forUpload) {
        auto *proceed = buttons->addButton(QStringLiteral("Continue to upload"), QDialogButtonBox::AcceptRole);
        proceed->setEnabled(!username_.isEmpty());
        connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
        connect(login, &QPushButton::clicked, proceed, [proceed] { proceed->setEnabled(false); });
        // Login completion below accepts the dialog when this is an upload handoff.
    }
    auto authenticate = [this, &dialog, credentials, identifier, password, login, logout, status, forUpload] {
        if (origin_.scheme() != QStringLiteral("https") && origin_.host() != QStringLiteral("127.0.0.1") && origin_.host() != QStringLiteral("localhost")) {
            status->setText(QStringLiteral("Website login requires an HTTPS repository.")); return;
        }
        const QString user = identifier->text().trimmed();
        if (user.isEmpty() || password->text().isEmpty()) { status->setText(QStringLiteral("Enter your username or email and password.")); return; }
        const QByteArray body = QJsonDocument(QJsonObject{{QStringLiteral("identifier"), user}, {QStringLiteral("password"), password->text()}}).toJson(QJsonDocument::Compact);
        password->clear();
        credentials->setEnabled(false);
        status->setText(QStringLiteral("Logging in…"));
        json(QStringLiteral("/api/v1/auth/login"), &dialog, [this, &dialog, credentials, login, logout, status, forUpload](int, const QJsonObject &result, const QString &error) {
            credentials->setEnabled(true);
            if (!error.isEmpty()) { status->setText(error); return; }
            const auto user = result.value(QStringLiteral("user")).toObject();
            username_ = user.value(QStringLiteral("username")).toString();
            role_ = user.value(QStringLiteral("role")).toString();
            if (username_.isEmpty()) { status->setText(QStringLiteral("The server did not confirm your account.")); return; }
            status->setText(QStringLiteral("Logged in as %1").arg(username_));
            credentials->hide(); logout->show();
            if (forUpload) dialog.accept();
        }, body, true);
    };
    connect(login, &QPushButton::clicked, &dialog, authenticate);
    connect(password, &QLineEdit::returnPressed, login, &QPushButton::click);
    connect(logout, &QPushButton::clicked, &dialog, [this, &dialog, credentials, logout, status] {
        logout->setEnabled(false);
        json(QStringLiteral("/api/v1/auth/logout"), &dialog, [this, credentials, logout, status](int, const QJsonObject &, const QString &error) {
            logout->setEnabled(true);
            if (!error.isEmpty()) { status->setText(error); return; }
            username_.clear(); role_.clear();
            // Drop any remaining session cookies as well as the displayed account.
            network_.setCookieJar(new QNetworkCookieJar(&network_));
            credentials->show(); logout->hide();
            status->setText(QStringLiteral("Logged out."));
        }, QByteArrayLiteral("{}"), true);
    });
    const int result = dialog.exec();
    return forUpload ? result == QDialog::Accepted && !username_.isEmpty() : !username_.isEmpty();
}

void AccountPanel::showUpload(QWidget *parent, const Stats &stats) {
    if (username_.isEmpty() && !showSettings(parent, stats, true)) return;
    QDialog dialog(parent);
    dialog.setObjectName(QStringLiteral("uploadDialog"));
    dialog.setWindowTitle(QStringLiteral("Upload a mod"));
    dialog.resize(600, 760);
    auto *outer = new QVBoxLayout(&dialog);
    auto *content = scrollContents(dialog, outer);
    auto *layout = new QVBoxLayout(content);
    layout->addWidget(message(QStringLiteral("Submit a car, bike or other mod to gtmods.site. Submissions require administrator approval before publication."), content));
    auto *fields = new QWidget(content);
    auto *form = new QFormLayout(fields);
    form->setFieldGrowthPolicy(QFormLayout::AllNonFixedFieldsGrow);
    form->setRowWrapPolicy(QFormLayout::WrapLongRows);
    auto line = [&](const QString &label, const QString &name, int limit) {
        auto *field = new QLineEdit(fields);
        field->setObjectName(name);
        field->setMaxLength(limit);
        form->addRow(label, field);
        return field;
    };
    auto *name = line(QStringLiteral("Mod name"), QStringLiteral("uploadName"), 120);
    auto *slug = line(QStringLiteral("URL slug"), QStringLiteral("uploadSlug"), 80);
    slug->setPlaceholderText(QStringLiteral("2–80 lowercase letters, numbers or hyphens"));
    auto *game = new QComboBox(fields);
    game->setObjectName(QStringLiteral("uploadGame"));
    game->addItem(QStringLiteral("GT3 Revisited"), QStringLiteral("gt3r"));
    game->addItem(QStringLiteral("GT4 Revisited"), QStringLiteral("gt4r"));
    game->addItem(QStringLiteral("Tourist Trophy: R-Spec"), QStringLiteral("tt-rspec"));
    form->addRow(QStringLiteral("Game"), game);
    auto *category = new QComboBox(fields);
    category->setObjectName(QStringLiteral("uploadCategory"));
    form->addRow(QStringLiteral("Category"), category);
    auto text = [&](const QString &label, const QString &objectName) {
        auto *field = new QPlainTextEdit(fields);
        field->setObjectName(objectName);
        field->setMaximumHeight(96);
        form->addRow(label, field);
        return field;
    };
    auto *description = text(QStringLiteral("Description"), QStringLiteral("uploadDescription"));
    auto *version = line(QStringLiteral("Version"), QStringLiteral("uploadVersion"), 40);
    auto *changelog = text(QStringLiteral("Changelog"), QStringLiteral("uploadChangelog"));
    auto *format = new QComboBox(fields);
    format->setObjectName(QStringLiteral("uploadFormat"));
    format->addItem(QStringLiteral("Native Revisited mod ZIP"), QStringLiteral("native"));
    format->addItem(QStringLiteral("PCSX2 texture pack ZIP"), QStringLiteral("pcsx2"));
    form->addRow(QStringLiteral("Package format"), format);
    auto *formatHelp = message(QStringLiteral("Use the Textures category. Include one pack with PNGs under replacements/ and matching dumps/ if available. The app converts it with the player's game disc."), fields);
    formatHelp->hide();
    form->addRow(formatHelp);
    connect(format, &QComboBox::currentIndexChanged, fields, [format, formatHelp] {
        formatHelp->setVisible(format->currentData().toString() == QStringLiteral("pcsx2"));
    });
    // Only texture packs of the two Gran Turismo games are converted from PCSX2's.
    connect(game, &QComboBox::currentIndexChanged, fields, [game, format, form] {
        const bool tt = game->currentData().toString() == QStringLiteral("tt-rspec");
        if (tt)
            format->setCurrentIndex(0);
        form->setRowVisible(format, !tt);
    });
    auto *license = line(QStringLiteral("License (optional)"), QStringLiteral("uploadLicense"), 160);
    license->setPlaceholderText(QStringLiteral("For example, MIT or All rights reserved"));
    auto pick = [&](const QString &title, const QString &objectName, const QString &filter) {
        auto *row = new QWidget(fields);
        auto *box = new QVBoxLayout(row);
        box->setContentsMargins(0, 0, 0, 0);
        auto *path = new QLineEdit(row);
        path->setObjectName(objectName);
        path->setReadOnly(true);
        auto *choose = new QPushButton(QStringLiteral("Choose file…"), row);
        box->addWidget(path); box->addWidget(choose);
        connect(choose, &QPushButton::clicked, row, [&dialog, path, title, filter] {
            const QString selected = QFileDialog::getOpenFileName(&dialog, title, {}, filter);
            if (!selected.isEmpty()) path->setText(selected);
        });
        form->addRow(title, row);
        return path;
    };
    // The pictures in order, each with its file's path.
    auto *pictureRow = new QWidget(fields);
    auto *pictureBox = new QVBoxLayout(pictureRow);
    pictureBox->setContentsMargins(0, 0, 0, 0);
    auto *pictures = new QListWidget(pictureRow);
    pictures->setObjectName(QStringLiteral("uploadPictures"));
    pictures->setAccessibleName(QStringLiteral("Pictures to upload"));
    pictures->setIconSize(QSize(120, 68));
    pictures->setFixedHeight(168);
    pictures->hide();
    auto *addPictures = new QPushButton(QStringLiteral("Add pictures…"), pictureRow);
    auto *firstPicture = new QPushButton(QStringLiteral("Put first"), pictureRow);
    auto *removePicture = new QPushButton(QStringLiteral("Remove picture"), pictureRow);
    auto *pictureActions = new QHBoxLayout;
    pictureActions->addWidget(firstPicture); pictureActions->addWidget(removePicture);
    pictureBox->addWidget(pictures); pictureBox->addWidget(addPictures); pictureBox->addLayout(pictureActions);
    firstPicture->hide(); removePicture->hide();
    form->addRow(QStringLiteral("Pictures (optional)"), pictureRow);
    auto *pictureHelp = message(QStringLiteral("JPEG or PNG; up to 4 MiB, 4096 pixels per side and 8.8 megapixels each."), fields);
    form->addRow(pictureHelp);
    auto *pictureProblem = message({}, fields);
    pictureProblem->setStyleSheet(QStringLiteral("color: #ff9c9c;"));
    pictureProblem->hide();
    form->addRow(pictureProblem);
    auto *archive = pick(QStringLiteral("Mod ZIP"), QStringLiteral("uploadArchive"), QStringLiteral("ZIP archives (*.zip)"));
    layout->addWidget(fields);
    auto *status = message(QStringLiteral("Checking your account and upload limits…"), content);
    status->setObjectName(QStringLiteral("uploadStatus"));
    layout->addWidget(status);
    auto *progress = new QProgressBar(content);
    progress->setRange(0, 100);
    progress->setAccessibleName(QStringLiteral("Upload progress"));
    progress->hide();
    layout->addWidget(progress);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close, &dialog);
    auto *submit = buttons->addButton(QStringLiteral("Submit for approval"), QDialogButtonBox::ActionRole);
    submit->setObjectName(QStringLiteral("uploadSubmit"));
    submit->setEnabled(false);
    outer->addWidget(buttons);
    struct State {
        qint64 maxArchive = 0, maxScreenshot = 0;
        int maxPictures = 1;
        int pending = 3;
        QString error;
        bool canceled = false;
        QPointer<QNetworkReply> active;
    };
    auto state = std::make_shared<State>();
    auto pictureButtons = [=] {
        const int row = pictures->currentRow();
        pictures->setVisible(pictures->count() > 0);
        firstPicture->setVisible(pictures->count() > 1);
        removePicture->setVisible(pictures->count() > 0);
        firstPicture->setEnabled(row > 0);
        removePicture->setEnabled(row >= 0);
    };
    connect(pictures, &QListWidget::currentRowChanged, fields, pictureButtons);
    connect(addPictures, &QPushButton::clicked, &dialog, [=, &dialog] {
        const QStringList paths = QFileDialog::getOpenFileNames(&dialog, QStringLiteral("Add pictures"), {}, QStringLiteral("Images (*.jpg *.jpeg *.png)"));
        if (paths.isEmpty()) return;
        pictureProblem->clear();
        for (const QString &path : paths) {
            if (pictures->count() >= state->maxPictures) {
                pictureProblem->setText(QStringLiteral("A mod can have at most %1 picture(s).").arg(state->maxPictures));
                break;
            }
            QByteArray data;
            QImage preview;
            const QString problem = readPicture(path, state->maxScreenshot, data, &preview);
            if (!problem.isEmpty()) { pictureProblem->setText(QFileInfo(path).fileName() + QStringLiteral(" was not added. ") + problem); continue; }
            auto *item = new QListWidgetItem(QIcon(QPixmap::fromImage(preview)), QFileInfo(path).fileName(), pictures);
            item->setData(Qt::UserRole, path);
            pictures->setCurrentItem(item);
        }
        pictureProblem->setVisible(!pictureProblem->text().isEmpty());
        pictureButtons();
    });
    connect(firstPicture, &QPushButton::clicked, fields, [=] {
        if (pictures->currentRow() < 1) return;
        pictures->insertItem(0, pictures->takeItem(pictures->currentRow()));
        pictures->setCurrentRow(0);
        pictureButtons();
    });
    connect(removePicture, &QPushButton::clicked, fields, [=] {
        delete pictures->takeItem(pictures->currentRow());
        pictureProblem->hide();
        pictureButtons();
    });
    auto ready = [state, status, submit] {
        if (--state->pending) return;
        if (state->error.isEmpty() && state->maxArchive > 0) {
            submit->setEnabled(true);
            status->setText(QStringLiteral("Choose your ZIP (up to %1 GiB) and complete the fields above.").arg(double(state->maxArchive) / (1LL << 30), 0, 'g', 3));
        } else status->setText(state->error.isEmpty() ? QStringLiteral("Uploads are unavailable.") : state->error);
    };
    json(QStringLiteral("/api/v1/auth/me"), &dialog, [this, state, ready](int code, const QJsonObject &user, const QString &error) {
        if (!error.isEmpty()) state->error = code == 401 ? QStringLiteral("Your session expired. Close this panel and use Upload again to log in.") : error;
        else {
            username_ = user.value(QStringLiteral("username")).toString();
            role_ = user.value(QStringLiteral("role")).toString();
            if (role_ != QStringLiteral("admin") && role_ != QStringLiteral("contributor"))
                state->error = QStringLiteral("Your website account does not have upload permission. Please contact the site administrator.");
        }
        ready();
    });
    json(QStringLiteral("/api/v1/mods/upload"), &dialog, [state, ready, pictureHelp](int, const QJsonObject &limits, const QString &error) {
        if (!error.isEmpty()) state->error = error;
        state->maxArchive = std::min(archiveLimit, limits.value(QStringLiteral("max_archive_bytes")).toInteger());
        state->maxScreenshot = std::min(screenshotLimit, limits.value(QStringLiteral("max_screenshot_bytes")).toInteger());
        state->maxPictures = qBound(1, limits.value(QStringLiteral("max_screenshots")).toInt(1), 20);
        if (state->maxPictures > 1)
            pictureHelp->setText(QStringLiteral("Up to %1 pictures. JPEG or PNG; up to 4 MiB, 4096 pixels per side and 8.8 megapixels each. The first one is also shown in the website's lists.").arg(state->maxPictures));
        ready();
    });
    json(QStringLiteral("/api/v1/categories"), &dialog, [state, ready, category, game](int, const QJsonObject &result, const QString &error) {
        if (!error.isEmpty()) state->error = error;
        // The chosen game's categories: a site that does not say whose they are has the Gran Turismo games' only.
        const QJsonArray items = result.value(QStringLiteral("items")).toArray();
        const auto fill = [items, category, game] {
            const QString key = game->currentData().toString();
            category->clear();
            for (const auto &value : items) {
                const auto item = value.toObject();
                const auto games = item.value(QStringLiteral("games"));
                const bool fits = games.isArray() ? games.toArray().contains(key) : key != QStringLiteral("tt-rspec");
                if (item.value(QStringLiteral("active")).toBool() && fits)
                    category->addItem(item.value(QStringLiteral("label")).toString(), item.value(QStringLiteral("slug")).toString());
            }
            const int usual = category->findData(key == QStringLiteral("tt-rspec") ? QStringLiteral("bikes") : QStringLiteral("cars"));
            if (usual >= 0) category->setCurrentIndex(usual);
        };
        fill();
        connect(game, &QComboBox::currentIndexChanged, category, fill);
        if (!category->count()) state->error = QStringLiteral("No upload categories are available. Please try again.");
        ready();
    });
    connect(submit, &QPushButton::clicked, &dialog, [=, &dialog] {
        if (state->active) return;
        const QString title = name->text().trimmed(), urlSlug = slug->text().trimmed(), ver = version->text().trimmed();
        const QString desc = description->toPlainText().trimmed(), changes = changelog->toPlainText().trimmed(), terms = license->text().trimmed();
        const QRegularExpression slugPattern(QStringLiteral("^[a-z0-9][a-z0-9-]{1,79}$"));
        const QRegularExpression versionPattern(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$"));
        if (title.toUtf8().size() < 2 || title.toUtf8().size() > 120 || !slugPattern.match(urlSlug).hasMatch() || !versionPattern.match(ver).hasMatch() || category->currentData().toString().isEmpty()) {
            status->setText(QStringLiteral("Enter a mod name, valid URL slug, game, category and version.")); return;
        }
        if (desc.toUtf8().size() > 8000 || changes.toUtf8().size() > 4000 || terms.toUtf8().size() > 160 || terms.contains(QRegularExpression(QStringLiteral("\\p{Cc}")))) {
            status->setText(QStringLiteral("Description: up to 8000 UTF-8 bytes; changelog: 4000; license: 160, without control characters.")); return;
        }
        if (format->currentData() == QStringLiteral("pcsx2") && category->currentData() != QStringLiteral("textures")) {
            status->setText(QStringLiteral("PCSX2 texture packs must use the Textures category.")); return;
        }
        if (pictures->count() > state->maxPictures) {
            status->setText(QStringLiteral("A mod can have at most %1 picture(s).").arg(state->maxPictures)); return;
        }
        QByteArray pictureData;
        QByteArrayList pictureSizes;
        for (int row = 0; row < pictures->count(); ++row) {
            QByteArray data;
            const QString problem = readPicture(pictures->item(row)->data(Qt::UserRole).toString(), state->maxScreenshot, data);
            if (!problem.isEmpty()) { status->setText(problem); return; }
            pictureData += data;
            pictureSizes += QByteArray::number(data.size());
        }
        const QJsonObject metadata{{QStringLiteral("name"), title}, {QStringLiteral("slug"), urlSlug},
            {QStringLiteral("game"), game->currentData().toString()}, {QStringLiteral("category"), category->currentData().toString()},
            {QStringLiteral("description"), desc}, {QStringLiteral("version"), ver}, {QStringLiteral("changelog"), changes},
            {QStringLiteral("license"), terms}, {QStringLiteral("packageFormat"), format->currentData().toString()}};
        const QByteArray prefix = QJsonDocument(metadata).toJson(QJsonDocument::Compact);
        auto *body = new UploadBody(prefix + pictureData, archive->text(), &dialog);
        if (!body->start() || body->archiveSize() > state->maxArchive) {
            status->setText(QStringLiteral("Choose a readable, nonempty ZIP within the server's upload limit.")); delete body; return;
        }
        // Check the file signature without relying on a content URI's filename.
        if (!body->seek(prefix.size() + pictureData.size()) || !body->read(4).startsWith("PK") || !body->seek(0)) {
            status->setText(QStringLiteral("The chosen archive is not a readable ZIP file.")); delete body; return;
        }
        auto req = request(QStringLiteral("/api/v1/mods/upload"));
        req.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/vnd.gtmods.upload"));
        req.setHeader(QNetworkRequest::ContentLengthHeader, body->size());
        req.setRawHeader("X-GTMods-Upload", "1");
        req.setRawHeader("X-GTMods-Metadata-Length", QByteArray::number(prefix.size()));
        if (!pictureSizes.isEmpty()) req.setRawHeader("X-GTMods-Screenshot-Length", pictureSizes.join(','));
        req.setAttribute(QNetworkRequest::DoNotBufferUploadDataAttribute, true);
        fields->setEnabled(false); submit->setEnabled(false);
        progress->setValue(0); progress->show();
        status->setText(QStringLiteral("Uploading…"));
        state->canceled = false;
        auto *reply = network_.post(req, body);
        body->setParent(reply);
        state->active = reply;
        buttons->button(QDialogButtonBox::Close)->setText(QStringLiteral("Cancel upload"));
        connect(reply, &QNetworkReply::uploadProgress, &dialog, [status, progress](qint64 sent, qint64 total) {
            if (total > 0) progress->setValue(int(100.0 * double(sent) / double(total)));
            status->setText(sent == total ? QStringLiteral("Transfer complete. Verifying archive…") : QStringLiteral("Uploading… %1 MiB sent").arg(double(sent) / (1 << 20), 0, 'f', 1));
        });
        readJson(reply, &dialog, [state, fields, submit, buttons, status, progress](int code, const QJsonObject &, const QString &error) {
            state->active = nullptr;
            progress->hide();
            buttons->button(QDialogButtonBox::Close)->setText(QStringLiteral("Close"));
            if (code == 201 && error.isEmpty()) {
                status->setText(QStringLiteral("Submitted for administrator approval. Your mod will appear on the website after approval."));
            } else {
                fields->setEnabled(true); submit->setEnabled(code != 401 && code != 403);
                status->setText(state->canceled ? QStringLiteral("Upload canceled before server confirmation. Check My submissions on the website before retrying.") :
                    error.isEmpty() ? QStringLiteral("The server did not confirm submission. Check My submissions on the website before retrying.") : error);
            }
        });
    });
    connect(buttons, &QDialogButtonBox::rejected, &dialog, [&dialog, state] {
        if (state->active) { state->canceled = true; state->active->abort(); }
        else dialog.reject();
    });
    dialog.exec();
    if (state->active) { state->canceled = true; state->active->abort(); }
}
