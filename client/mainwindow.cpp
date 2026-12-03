#include "mainwindow.h"
#include "gameprofiles.h"
#include "theme.h"

#include <QComboBox>
#include <QSplitter>
#include <QSignalBlocker>
#include <QPixmap>
#include <QPlainTextEdit>
#include <QBuffer>
#include <QImageReader>
#include <QFrame>
#include <QCryptographicHash>
#include <QDesktopServices>
#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QLocale>
#include <QListWidget>
#include <QMainWindow>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QProgressBar>
#include <QPushButton>
#include <QRegularExpression>
#include <QSaveFile>
#include <QSettings>
#include <QStandardPaths>
#include <QStatusBar>
#include <QTimer>
#include <QUrlQuery>
#include <QVBoxLayout>

#include <memory>

namespace {
constexpr qint64 archiveLimit = 8LL * 1024 * 1024 * 1024;
constexpr qint64 catalogLimit = 3LL * 1024 * 1024;

struct CatalogEntry {
    qint64 id = 0;
    qint64 size = 0;
    QByteArray checksum;
    QString name;
    QString slug;
    QString game;
    QString category;
    QString version;
    QString description;
    QString changelog;
    QString license;
    bool screenshot = false;

    bool canDownload() const
    {
        return id > 0 && size > 0 && size <= archiveLimit && checksum.size() == 32;
    }
};

void setRelease(CatalogEntry &entry, const QJsonObject &object)
{
    static const QRegularExpression digest(QStringLiteral("^[0-9a-fA-F]{64}$"));
    entry.id = object.value(QStringLiteral("id")).toInteger();
    entry.size = object.value(QStringLiteral("size_bytes")).toInteger();
    const QString checksum = object.value(QStringLiteral("sha256")).toString();
    entry.checksum = digest.match(checksum).hasMatch() ? QByteArray::fromHex(checksum.toLatin1()) : QByteArray();
    entry.version = object.value(QStringLiteral("version")).toString();
    entry.changelog = object.value(QStringLiteral("changelog")).toString();
    entry.license = object.value(QStringLiteral("license")).toString();
    entry.screenshot = object.value(QStringLiteral("has_screenshot")).toBool();
}

bool validVersion(const QString &version)
{
    static const QRegularExpression pattern(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$"));
    return pattern.match(version).hasMatch();
}

QLabel *label(const QString &text, const char *style, QWidget *parent)
{
    auto *item = new QLabel(text, parent);
    item->setObjectName(QString::fromLatin1(style));
    item->setTextFormat(Qt::PlainText);
    return item;
}

void addFilter(QListWidget *list, const QString &title, const QString &key = {})
{
    auto *row = new QListWidgetItem(title, list);
    row->setData(Qt::UserRole, key);
}

QString filterValue(const QListWidget *list)
{
    const auto *row = list->currentItem();
    return row ? row->data(Qt::UserRole).toString() : QString();
}

struct Transfer {
    Transfer(const QString &name, const CatalogEntry &entry)
        : file(name), size(entry.size), checksum(entry.checksum)
    {}

    QSaveFile file;
    qint64 size;
    QByteArray checksum;
    QCryptographicHash hash{QCryptographicHash::Sha256};
    QString error;
    qint64 received = 0;
};

class MainWindow final : public QMainWindow {
public:
    explicit MainWindow(const QUrl &origin)
        : origin_(origin)
    {
        setWindowTitle(QStringLiteral("GT Mod Manager"));
        resize(1120, 720);
        setStyleSheet(desktopTheme());
        auto *body = new QWidget(this);
        body->setObjectName(QStringLiteral("workspace"));
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);

        auto *topbar = new QWidget(body);
        topbar->setObjectName(QStringLiteral("topbar"));
        auto *header = new QHBoxLayout(topbar);
        header->setContentsMargins(22, 10, 22, 10);
        header->addWidget(label(QStringLiteral("GT"), "brandMark", topbar));
        header->addWidget(label(QStringLiteral("MOD MANAGER"), "brandName", topbar));
        header->addStretch();
        auto *refresh = new QPushButton(QStringLiteral("Refresh catalog"), topbar);
        header->addWidget(refresh);
        layout->addWidget(topbar);

        auto *workspace = new QHBoxLayout();
        workspace->setSpacing(0);
        workspace->addWidget(buildSidebar(body));
        auto *main = new QWidget(body);
        auto *content = new QVBoxLayout(main);
        content->setContentsMargins(20, 20, 20, 14);
        content->setSpacing(12);
        auto *hero = new QFrame(main);
        hero->setObjectName(QStringLiteral("hero"));
        auto *intro = new QVBoxLayout(hero);
        intro->setContentsMargins(16, 13, 16, 13);
        intro->addWidget(label(QStringLiteral("Discover mods"), "pageTitle", hero));
        search_ = new QLineEdit(hero);
        search_->setPlaceholderText(QStringLiteral("Search mods"));
        search_->setAccessibleName(QStringLiteral("Search mods"));
        search_->setMaxLength(80);
        intro->addWidget(search_);
        content->addWidget(hero);

        auto *columns = new QSplitter(Qt::Horizontal, main);
        columns->setChildrenCollapsible(false);
        auto *catalog = new QFrame(columns);
        catalog->setObjectName(QStringLiteral("panel"));
        auto *catalogLayout = new QVBoxLayout(catalog);
        catalogLayout->addWidget(label(QStringLiteral("Latest modifications"), "sectionTitle", catalog));
        list_ = new QListWidget(catalog);
        list_->setObjectName(QStringLiteral("catalog"));
        list_->setAccessibleName(QStringLiteral("Approved mods"));
        list_->setWordWrap(true);
        catalogLayout->addWidget(list_, 1);
        more_ = new QPushButton(QStringLiteral("Load more"), catalog);
        catalogLayout->addWidget(more_);
        columns->addWidget(catalog);
        columns->addWidget(buildDetails(columns));
        columns->setStretchFactor(0, 1);
        columns->setStretchFactor(1, 2);
        columns->setSizes({300, 530});
        content->addWidget(columns, 1);
        workspace->addWidget(main, 1);
        layout->addLayout(workspace, 1);
        setCentralWidget(body);
        statusBar()->showMessage(QStringLiteral("Loading catalog…"));

        auto *searchTimer = new QTimer(this);
        searchTimer->setSingleShot(true);
        searchTimer->setInterval(250);
        connect(search_, &QLineEdit::textChanged, this, [this, searchTimer] {
            more_->hide();
            searchTimer->start();
        });
        connect(searchTimer, &QTimer::timeout, this, [this] { loadCatalog(); });
        connect(game_, &QListWidget::currentRowChanged, this, [this] { loadCatalog(); });
        connect(category_, &QListWidget::currentRowChanged, this, [this] { loadCatalog(); });
        connect(refresh, &QPushButton::clicked, this, [this] { loadCatalog(); });
        connect(more_, &QPushButton::clicked, this, [this] { loadCatalog(true); });
        connect(list_, &QListWidget::currentRowChanged, this, [this] { selectMod(); });
        connect(versions_, &QComboBox::currentIndexChanged, this, [this] { showRelease(); });
        connect(fetch_, &QPushButton::clicked, this, [this] { download(); });
        connect(cancel_, &QPushButton::clicked, this, [this] {
            if (downloadReply_) {
                downloadReply_->abort();
            }
        });
        more_->hide();
        showRelease();
        loadCatalog();
    }

private:
    QWidget *buildSidebar(QWidget *parent)
    {
        auto *sidebar = new QWidget(parent);
        sidebar->setObjectName(QStringLiteral("sidebar"));
        sidebar->setFixedWidth(192);
        auto *filters = new QVBoxLayout(sidebar);
        filters->setContentsMargins(12, 16, 12, 12);
        filters->addWidget(label(QStringLiteral("GAMES"), "sectionLabel", sidebar));
        game_ = new QListWidget(sidebar);
        game_->setObjectName(QStringLiteral("filters"));
        game_->setAccessibleName(QStringLiteral("Game filter"));
        addFilter(game_, QStringLiteral("All games"));
        for (const QString &key : {QStringLiteral("gt3r"), QStringLiteral("gt4r")})
            addFilter(game_, gameProfile(key).label, key);
        game_->setCurrentRow(0);
        game_->setFixedHeight(108);
        filters->addWidget(game_);

        filters->addWidget(label(QStringLiteral("CATEGORIES"), "sectionLabel", sidebar));
        category_ = new QListWidget(sidebar);
        category_->setObjectName(QStringLiteral("filters"));
        category_->setAccessibleName(QStringLiteral("Category filter"));
        addFilter(category_, QStringLiteral("All categories"));
        for (const char *category : {"Textures", "Liveries", "Cars", "Tracks", "Audio", "Gameplay", "Utilities"}) {
            const QString name = QString::fromLatin1(category);
            addFilter(category_, name, name.toLower());
        }
        category_->setCurrentRow(0);
        filters->addWidget(category_, 1);

        filters->addWidget(label(QStringLiteral("MOD FOLDERS"), "sectionLabel", sidebar));
        for (const QString &key : {QStringLiteral("gt3r"), QStringLiteral("gt4r")}) {
            auto *button = new QPushButton(gameProfile(key).label, sidebar);
            connect(button, &QPushButton::clicked, this, [this, key] { openGameFolder(key); });
            filters->addWidget(button);
        }
        return sidebar;
    }

    QWidget *buildDetails(QWidget *parent)
    {
        auto *panel = new QFrame(parent);
        panel->setObjectName(QStringLiteral("panel"));
        auto *layout = new QVBoxLayout(panel);
        layout->setContentsMargins(14, 14, 14, 12);
        title_ = label(QStringLiteral("Select a mod"), "modTitle", panel);
        title_->setWordWrap(true);
        meta_ = label({}, "muted", panel);
        meta_->setWordWrap(true);
        layout->addWidget(title_);
        layout->addWidget(meta_);
        screenshot_ = label({}, "screenshot", panel);
        screenshot_->setAlignment(Qt::AlignCenter);
        screenshot_->hide();
        layout->addWidget(screenshot_);
        details_ = new QPlainTextEdit(panel);
        details_->setReadOnly(true);
        details_->setAccessibleName(QStringLiteral("Mod description and release notes"));
        layout->addWidget(details_, 1);

        auto *actions = new QHBoxLayout();
        actions->addWidget(label(QStringLiteral("Version"), "muted", panel));
        versions_ = new QComboBox(panel);
        versions_->setAccessibleName(QStringLiteral("Mod versions"));
        actions->addWidget(versions_, 1);
        fetch_ = new QPushButton(QStringLiteral("Download ZIP"), panel);
        fetch_->setObjectName(QStringLiteral("download"));
        actions->addWidget(fetch_);
        cancel_ = new QPushButton(QStringLiteral("Cancel download"), panel);
        actions->addWidget(cancel_);
        layout->addLayout(actions);
        progress_ = new QProgressBar(panel);
        progress_->setRange(0, 100);
        progress_->hide();
        layout->addWidget(progress_);
        return panel;
    }

    template<class OnFinish>
    void readResponse(QNetworkReply *reply, qint64 limit, OnFinish finish)
    {
        auto data = std::make_shared<QByteArray>();
        const auto read = [reply, limit, data] {
            if (reply->bytesAvailable() > limit - data->size()) {
                reply->abort();
                return;
            }
            data->append(reply->readAll());
        };
        connect(reply, &QNetworkReply::readyRead, this, read);
        connect(reply, &QNetworkReply::finished, this, [reply, data, read, finish] {
            reply->deleteLater();
            if (reply->error() == QNetworkReply::NoError)
                read();
            finish(reply, *data);
        });
    }

    QUrl endpoint(const QString &path) const
    {
        QUrl url = origin_;
        url.setPath(path);
        return url;
    }

    QNetworkReply *get(const QUrl &url)
    {
        QNetworkRequest request(url);
        request.setAttribute(QNetworkRequest::RedirectPolicyAttribute, QNetworkRequest::SameOriginRedirectPolicy);
        request.setTransferTimeout(30000);
        auto *reply = network_.get(request);
        reply->setReadBufferSize(256 * 1024);
        return reply;
    }

    void loadCatalog(bool append = false)
    {
        auto *previous = catalogReply_;
        catalogReply_ = nullptr;
        if (previous)
            previous->abort();
        QUrl url = endpoint(QStringLiteral("/api/v1/mods"));
        QUrlQuery query;
        query.addQueryItem(QStringLiteral("game"), filterValue(game_));
        query.addQueryItem(QStringLiteral("category"), filterValue(category_));
        query.addQueryItem(QStringLiteral("q"), search_->text().trimmed());
        if (append)
            query.addQueryItem(QStringLiteral("before"), QString::fromLatin1(next_));
        url.setQuery(query);
        more_->hide();
        statusBar()->showMessage(QStringLiteral("Loading catalog…"));

        auto *reply = get(url);
        catalogReply_ = reply;
        readResponse(reply, catalogLimit, [this, append](QNetworkReply *reply, const QByteArray &data) {
            if (catalogReply_ != reply)
                return;
            catalogReply_ = nullptr;
            const auto json = QJsonDocument::fromJson(data);
            if (reply->error() != QNetworkReply::NoError || !json.isArray()) {
                statusBar()->showMessage(QStringLiteral("Could not load the catalog."));
                more_->setVisible(append && !next_.isEmpty());
                return;
            }
            if (!append) {
                entries_.clear();
                list_->clear();
            }
            static const QRegularExpression slug(QStringLiteral("^[a-z0-9][a-z0-9-]{1,79}$"));
            for (const auto &value : json.array()) {
                const auto object = value.toObject();
                CatalogEntry entry;
                setRelease(entry, object);
                entry.name = object.value(QStringLiteral("name")).toString();
                entry.slug = object.value(QStringLiteral("slug")).toString();
                entry.game = object.value(QStringLiteral("game")).toString();
                entry.category = object.value(QStringLiteral("category")).toString();
                entry.description = object.value(QStringLiteral("description")).toString();
                if (entry.name.isEmpty() || !slug.match(entry.slug).hasMatch() || !validVersion(entry.version) ||
                    (entry.game != QStringLiteral("gt3r") && entry.game != QStringLiteral("gt4r"))) {
                    continue;
                }
                entries_.append(entry);
                list_->addItem(entry.name + QStringLiteral("\n") + entry.version + QStringLiteral(" · ") +
                               gameProfile(entry.game).label + QStringLiteral(" · ") + entry.category);
            }
            next_ = reply->rawHeader(QByteArrayLiteral("X-GTMods-Next-Cursor"));
            more_->setVisible(next_.toLongLong() > 0);
            statusBar()->showMessage(entries_.isEmpty() ? QStringLiteral("No approved mods match these filters.") : QString());
            if (!entries_.isEmpty() && list_->currentRow() < 0)
                list_->setCurrentRow(0);
        });
    }

    const CatalogEntry *selection() const
    {
        const int row = list_->currentRow();
        return row >= 0 && row < entries_.size() ? &entries_.at(row) : nullptr;
    }

    void selectMod()
    {
        auto *previous = detailsReply_;
        detailsReply_ = nullptr;
        if (previous)
            previous->abort();

        const auto *entry = selection();
        title_->setText(entry ? entry->name : QStringLiteral("Select a mod"));
        meta_->setText(entry ? gameProfile(entry->game).label + QStringLiteral(" · ") + entry->category : QString());
        description_ = entry ? entry->description : QString();
        setVersions(entry ? QList<CatalogEntry>{*entry} : QList<CatalogEntry>());
        if (!entry)
            return;

        const auto base = *entry;
        detailsReply_ = get(endpoint(QStringLiteral("/api/v1/mods/") + base.game + u'/' + base.slug));
        readResponse(detailsReply_, catalogLimit, [this, base](QNetworkReply *reply, const QByteArray &data) {
            if (detailsReply_ != reply)
                return;
            detailsReply_ = nullptr;
            if (reply->error() != QNetworkReply::NoError)
                return;
            const QJsonObject mod = QJsonDocument::fromJson(data).object();
            QList<CatalogEntry> releases;
            for (const auto &value : mod.value(QStringLiteral("versions")).toArray()) {
                auto release = base;
                setRelease(release, value.toObject());
                if (release.id > 0 && validVersion(release.version))
                    releases.append(release);
            }
            if (releases.isEmpty())
                return;
            description_ = mod.value(QStringLiteral("description")).toString();
            const QString contributor = mod.value(QStringLiteral("username")).toString();
            if (!contributor.isEmpty())
                meta_->setText(meta_->text() + QStringLiteral(" · By ") + contributor);
            setVersions(releases);
        });
    }

    void setVersions(const QList<CatalogEntry> &releases)
    {
        const QSignalBlocker blocker(versions_);
        releases_ = releases;
        versions_->clear();
        for (const auto &release : releases_)
            versions_->addItem(release.version);
        versions_->setEnabled(!releases_.isEmpty());
        showRelease();
    }

    const CatalogEntry *selectedRelease() const
    {
        const int row = versions_->currentIndex();
        return row >= 0 && row < releases_.size() ? &releases_.at(row) : nullptr;
    }

    void showRelease()
    {
        const auto *release = selectedRelease();
        QStringList text;
        if (!description_.isEmpty())
            text.append(description_);
        if (release) {
            if (!release->changelog.isEmpty())
                text.append(QStringLiteral("Changelog\n") + release->changelog);
            if (!release->license.isEmpty())
                text.append(QStringLiteral("License: ") + release->license);
            if (release->size > 0)
                text.append(QStringLiteral("ZIP size: %1").arg(locale().formattedDataSize(release->size)));
            if (!release->checksum.isEmpty())
                text.append(QStringLiteral("SHA-256\n") + QString::fromLatin1(release->checksum.toHex()));
        }
        details_->setPlainText(text.join(QStringLiteral("\n\n")));
        showScreenshot(release);
        updateDownloadActions();
    }

    void showScreenshot(const CatalogEntry *release)
    {
        auto *previous = screenshotReply_;
        screenshotReply_ = nullptr;
        if (previous)
            previous->abort();
        screenshot_->clear();
        screenshot_->hide();
        if (!release || !release->screenshot)
            return;
        screenshotReply_ = get(endpoint(QStringLiteral("/api/v1/versions/%1/screenshot").arg(release->id)));
        readResponse(screenshotReply_, 4 * 1024 * 1024, [this](QNetworkReply *reply, const QByteArray &data) {
            if (screenshotReply_ != reply)
                return;
            screenshotReply_ = nullptr;
            if (reply->error() != QNetworkReply::NoError)
                return;
            QBuffer buffer;
            buffer.setData(data);
            buffer.open(QIODevice::ReadOnly);
            QImageReader image(&buffer, "jpeg");
            const QSize size = image.size();
            if (!size.isValid() || size.width() > 4096 || size.height() > 4096)
                return;
            image.setScaledSize(size.scaled(qMax(150, screenshot_->width()), 160, Qt::KeepAspectRatio));
            const auto pixmap = QPixmap::fromImage(image.read());
            if (!pixmap.isNull()) {
                screenshot_->setPixmap(pixmap);
                screenshot_->show();
            }
        });
    }

    void updateDownloadActions()
    {
        const auto *release = selectedRelease();
        fetch_->setEnabled(release && release->canDownload() && !downloadReply_);
        fetch_->setToolTip(release && !release->canDownload() ?
            QStringLiteral("Archive size and checksum are unavailable from this repository.") : QString());
        cancel_->setVisible(downloadReply_ != nullptr);
    }

    void download()
    {
        const auto *selected = selectedRelease();
        if (!selected || !selected->canDownload() || downloadReply_)
            return;
        const auto entry = *selected;
        const QString filename = entry.slug + u'-' + entry.version + QStringLiteral(".zip");
        const QString suggested = QDir(QStandardPaths::writableLocation(QStandardPaths::DownloadLocation)).filePath(filename);
        const QString path = QFileDialog::getSaveFileName(this, QStringLiteral("Save mod ZIP"), suggested,
                                                           QStringLiteral("ZIP archives (*.zip)"));
        if (path.isEmpty())
            return;

        auto transfer = std::make_shared<Transfer>(path, entry);
        if (!transfer->file.open(QIODevice::WriteOnly)) {
            statusBar()->showMessage(transfer->file.errorString());
            return;
        }
        auto *reply = get(endpoint(QStringLiteral("/api/v1/versions/%1/download").arg(entry.id)));
        downloadReply_ = reply;
        updateDownloadActions();
        progress_->setValue(0);
        progress_->show();
        statusBar()->showMessage(QStringLiteral("Downloading %1…").arg(entry.name));
        const auto read = [this, reply, transfer] {
            while (reply->bytesAvailable() > 0 && transfer->error.isEmpty()) {
                const QByteArray chunk = reply->read(128 * 1024);
                if (chunk.isEmpty())
                    break;
                if (chunk.size() > transfer->size - transfer->received ||
                    transfer->file.write(chunk) != chunk.size()) {
                    transfer->error = QStringLiteral("Download exceeded its expected size or could not be written.");
                    reply->abort();
                    return;
                }
                transfer->received += chunk.size();
                transfer->hash.addData(chunk);
                progress_->setValue(int(100 * transfer->received / transfer->size));
            }
        };
        connect(reply, &QNetworkReply::readyRead, this, read);
        connect(reply, &QNetworkReply::finished, this, [this, reply, transfer, read] {
            reply->deleteLater();
            if (reply->error() == QNetworkReply::NoError)
                read();
            downloadReply_ = nullptr;
            progress_->hide();
            updateDownloadActions();
            if (!transfer->error.isEmpty()) {
                statusBar()->showMessage(transfer->error);
            } else if (reply->error() != QNetworkReply::NoError) {
                statusBar()->showMessage(reply->error() == QNetworkReply::OperationCanceledError ?
                    QStringLiteral("Download canceled.") : reply->errorString());
            } else if (transfer->received != transfer->size || transfer->hash.result() != transfer->checksum) {
                statusBar()->showMessage(QStringLiteral("Download failed size or SHA-256 verification."));
            } else if (!transfer->file.commit()) {
                statusBar()->showMessage(transfer->file.errorString());
            } else {
                statusBar()->showMessage(QStringLiteral("ZIP downloaded and SHA-256 verified."));
            }
        });
    }

    void openGameFolder(const QString &key)
    {
        const auto &game = gameProfile(key);
        QSettings settings;
        const QString setting = QStringLiteral("modsFolders/") + key;
        QString path = settings.value(setting).toString();
        if (!QFileInfo(path).isDir())
            path = game.modsDirectory();
        if (path.isEmpty()) {
            path = QFileDialog::getExistingDirectory(this, QStringLiteral("Choose the %1 mods folder").arg(game.label));
            if (path.isEmpty())
                return;
            settings.setValue(setting, path);
        }
        if (!QDesktopServices::openUrl(QUrl::fromLocalFile(path)))
            statusBar()->showMessage(QStringLiteral("Could not open %1").arg(path));
    }

    QUrl origin_;
    QNetworkAccessManager network_;
    QNetworkReply *catalogReply_ = nullptr;
    QNetworkReply *downloadReply_ = nullptr;
    QNetworkReply *detailsReply_ = nullptr;
    QNetworkReply *screenshotReply_ = nullptr;
    QList<CatalogEntry> entries_;
    QByteArray next_;
    QList<CatalogEntry> releases_;
    QString description_;
    QListWidget *game_;
    QListWidget *category_;
    QLineEdit *search_;
    QListWidget *list_;
    QLabel *title_;
    QLabel *meta_;
    QLabel *screenshot_;
    QPlainTextEdit *details_;
    QComboBox *versions_;
    QPushButton *more_;
    QPushButton *fetch_;
    QPushButton *cancel_;
    QProgressBar *progress_;
};
}

std::unique_ptr<QMainWindow> createMainWindow(const QUrl &origin)
{
    return std::make_unique<MainWindow>(origin);
}
