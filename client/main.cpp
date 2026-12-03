#include "gameprofiles.h"

#include <QApplication>
#include <QComboBox>
#include <QCommandLineParser>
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

    bool canDownload() const
    {
        return id > 0 && size > 0 && size <= archiveLimit && checksum.size() == 32;
    }
};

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
        resize(860, 580);
        auto *body = new QWidget(this);
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(20, 20, 20, 16);

        auto *title = new QLabel(QStringLiteral("Discover mods"), body);
        auto titleFont = title->font();
        titleFont.setPointSize(titleFont.pointSize() + 9);
        titleFont.setBold(true);
        title->setFont(titleFont);
        layout->addWidget(title);

        auto *filters = new QHBoxLayout();
        game_ = new QComboBox(body);
        game_->addItem(QStringLiteral("All games"), QString());
        for (const QString &key : {QStringLiteral("gt3r"), QStringLiteral("gt4r")}) {
            game_->addItem(gameProfile(key).label, key);
        }
        game_->setAccessibleName(QStringLiteral("Game filter"));
        search_ = new QLineEdit(body);
        search_->setPlaceholderText(QStringLiteral("Search mods"));
        search_->setAccessibleName(QStringLiteral("Search mods"));
        search_->setMaxLength(80);
        auto *refresh = new QPushButton(QStringLiteral("Refresh"), body);
        filters->addWidget(game_);
        filters->addWidget(search_, 1);
        filters->addWidget(refresh);
        layout->addLayout(filters);

        list_ = new QListWidget(body);
        list_->setAccessibleName(QStringLiteral("Approved mods"));
        layout->addWidget(list_, 1);

        details_ = new QLabel(body);
        details_->setTextFormat(Qt::PlainText);
        details_->setWordWrap(true);
        details_->setMaximumHeight(120);
        layout->addWidget(details_);
        auto *actions = new QHBoxLayout();
        more_ = new QPushButton(QStringLiteral("Load more"), body);
        page_ = new QPushButton(QStringLiteral("View mod page"), body);
        fetch_ = new QPushButton(QStringLiteral("Download ZIP"), body);
        cancel_ = new QPushButton(QStringLiteral("Cancel download"), body);
        actions->addWidget(more_);
        actions->addStretch();
        actions->addWidget(page_);
        actions->addWidget(fetch_);
        actions->addWidget(cancel_);
        layout->addLayout(actions);

        progress_ = new QProgressBar(body);
        progress_->setRange(0, 100);
        progress_->hide();
        layout->addWidget(progress_);

        auto *directories = new QHBoxLayout();
        for (const QString &key : {QStringLiteral("gt3r"), QStringLiteral("gt4r")}) {
            auto *gameFolder = new QPushButton(gameProfile(key).label + QStringLiteral(" mods folder"), body);
            connect(gameFolder, &QPushButton::clicked, this, [this, key] { openGameFolder(key); });
            directories->addWidget(gameFolder);
        }
        directories->addStretch();
        layout->addLayout(directories);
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
        connect(game_, &QComboBox::currentIndexChanged, this, [this] { loadCatalog(); });
        connect(refresh, &QPushButton::clicked, this, [this] { loadCatalog(); });
        connect(more_, &QPushButton::clicked, this, [this] { loadCatalog(true); });
        connect(list_, &QListWidget::currentRowChanged, this, [this] { updateSelection(); });
        connect(page_, &QPushButton::clicked, this, [this] {
            if (const auto *entry = selection()) {
                QDesktopServices::openUrl(endpoint(QStringLiteral("/mods/") + entry->game + u'/' + entry->slug));
            }
        });
        connect(fetch_, &QPushButton::clicked, this, [this] { download(); });
        connect(cancel_, &QPushButton::clicked, this, [this] {
            if (downloadReply_) {
                downloadReply_->abort();
            }
        });
        more_->hide();
        updateSelection();
        loadCatalog();
    }

private:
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
        query.addQueryItem(QStringLiteral("game"), game_->currentData().toString());
        query.addQueryItem(QStringLiteral("q"), search_->text().trimmed());
        if (append)
            query.addQueryItem(QStringLiteral("before"), QString::fromLatin1(next_));
        url.setQuery(query);
        more_->hide();
        statusBar()->showMessage(QStringLiteral("Loading catalog…"));

        auto *reply = get(url);
        catalogReply_ = reply;
        auto data = std::make_shared<QByteArray>();
        const auto read = [reply, data] {
            if (reply->bytesAvailable() > catalogLimit - data->size()) {
                reply->abort();
                return;
            }
            data->append(reply->readAll());
        };
        connect(reply, &QNetworkReply::readyRead, this, read);
        connect(reply, &QNetworkReply::finished, this, [this, reply, data, read, append] {
            reply->deleteLater();
            if (catalogReply_ != reply)
                return;
            catalogReply_ = nullptr;
            if (reply->error() == QNetworkReply::NoError)
                read();
            const auto json = QJsonDocument::fromJson(*data);
            if (reply->error() != QNetworkReply::NoError || !json.isArray()) {
                statusBar()->showMessage(QStringLiteral("Could not load the catalog."));
                more_->setVisible(append && !next_.isEmpty());
                return;
            }
            if (!append) {
                entries_.clear();
                list_->clear();
            }
            static const QRegularExpression digest(QStringLiteral("^[0-9a-fA-F]{64}$"));
            static const QRegularExpression slug(QStringLiteral("^[a-z0-9][a-z0-9-]{1,79}$"));
            static const QRegularExpression version(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$"));
            for (const auto &value : json.array()) {
                const auto object = value.toObject();
                CatalogEntry entry;
                entry.id = object.value(QStringLiteral("id")).toInteger();
                entry.size = object.value(QStringLiteral("size_bytes")).toInteger();
                const QString checksum = object.value(QStringLiteral("sha256")).toString();
                if (digest.match(checksum).hasMatch())
                    entry.checksum = QByteArray::fromHex(checksum.toLatin1());
                entry.name = object.value(QStringLiteral("name")).toString();
                entry.slug = object.value(QStringLiteral("slug")).toString();
                entry.game = object.value(QStringLiteral("game")).toString();
                entry.category = object.value(QStringLiteral("category")).toString();
                entry.version = object.value(QStringLiteral("version")).toString();
                entry.description = object.value(QStringLiteral("description")).toString();
                if (entry.name.isEmpty() || !slug.match(entry.slug).hasMatch() || !version.match(entry.version).hasMatch() ||
                    (entry.game != QStringLiteral("gt3r") && entry.game != QStringLiteral("gt4r"))) {
                    continue;
                }
                entries_.append(entry);
                list_->addItem(entry.name + QStringLiteral(" · ") + entry.version + QStringLiteral(" · ") +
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

    void updateSelection()
    {
        const auto *entry = selection();
        details_->setText(entry ? entry->description : QString());
        page_->setEnabled(entry != nullptr);
        fetch_->setEnabled(entry && entry->canDownload() && !downloadReply_);
        cancel_->setVisible(downloadReply_ != nullptr);
    }

    void download()
    {
        const auto *selected = selection();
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
        updateSelection();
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
            updateSelection();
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
    QList<CatalogEntry> entries_;
    QByteArray next_;
    QComboBox *game_;
    QLineEdit *search_;
    QListWidget *list_;
    QLabel *details_;
    QPushButton *more_;
    QPushButton *page_;
    QPushButton *fetch_;
    QPushButton *cancel_;
    QProgressBar *progress_;
};
}

int main(int argc, char **argv)
{
    QApplication app(argc, argv);
    QCoreApplication::setOrganizationName(QStringLiteral("GTModManager"));
    QCoreApplication::setApplicationName(QStringLiteral("GT Mod Manager"));
    QCommandLineParser parser;
    parser.addHelpOption();
    const QCommandLineOption repository(
        QStringLiteral("repository"), QStringLiteral("Repository origin"), QStringLiteral("url"),
        QStringLiteral("https://gtmods.privatedns.org"));
    parser.addOption(repository);
    parser.process(app);
    const QUrl origin(parser.value(repository));
    if (!origin.isValid() || origin.host().isEmpty() || !origin.userInfo().isEmpty() ||
        (origin.scheme() != QStringLiteral("https") && origin.scheme() != QStringLiteral("http")) ||
        (origin.path() != QStringLiteral("/") && !origin.path().isEmpty()) ||
        origin.hasQuery() || origin.hasFragment()) {
        parser.showHelp(1);
    }
    MainWindow window(origin);
    window.show();
    return app.exec();
}
