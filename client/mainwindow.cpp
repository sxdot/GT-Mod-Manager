#include "mainwindow.h"
#include "accountpanel.h"
#include "carpages.h"
#include <QPointer>
#include "gameprofiles.h"
#include "modupdates.h"
#include "installerclient.h"
#include "modcheck.h"
#include "theme.h"

#include <QComboBox>
#include <QMenu>
#include <QDialog>
#include <QDialogButtonBox>
#include <QProcess>
#include <QCloseEvent>
#include <QSplitter>
#include <QStackedWidget>
#include <QSignalBlocker>
#include <QPixmap>
#include <QPlainTextEdit>
#include <QBuffer>
#include <QImageReader>
#include <QFrame>
#include <QCryptographicHash>
#include <QDesktopServices>
#include <QDir>
#include <QFile>
#include <QFileDialog>
#include <QCheckBox>
#include <QInputDialog>
#include <QScrollArea>
#include <QProxyStyle>
#include <QScroller>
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
#include <QMap>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QProgressBar>
#include <QMessageBox>
#include <QTemporaryDir>
#include <QPushButton>
#include <QRegularExpression>
#include <QSaveFile>
#include <QSet>
#include <QSettings>
#include <QStandardPaths>
#include <QStatusBar>
#include <QTimer>
#include <QUrlQuery>
#include <QVBoxLayout>

#include <algorithm>
#include <functional>
#include <memory>
#include <tuple>

#ifdef Q_OS_ANDROID
#include <QEventLoop>
#include <QJniObject>
#include <QtCore/private/qandroidextras_p.h>
#endif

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
    QString folder; // an installed mod's (first) folder in the mods folder
    // The game whose mods folder it is (or goes) in, when that is settled: specii for a GT4 Revisited mod (game gt4r, as
    // the site and the installer's key have it) in GT4 SpecII Revisited's own folder.
    QString target;
    int pictures = 0;
    bool pcsx2 = false;
    bool includesDumps = false;
    // An installed mod: the newer version the site has (empty: none), and whether it is a GT4 Revisited mod converted
    // for GT3 Revisited (the site has it as GT4 Revisited's).
    QString update;
    bool converted = false;

    bool canDownload() const
    {
        return id > 0 && size > 0 && size <= archiveLimit && checksum.size() == 32;
    }
};

QString targetGame(const CatalogEntry &entry)
{
    return entry.target.isEmpty() ? entry.game : entry.target;
}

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
    // A site from before there could be several only says whether there is one.
    entry.pictures = object.value(QStringLiteral("has_screenshot")).toBool()
        ? qBound(1, object.value(QStringLiteral("pictures")).toInt(1), 20) : 0;
    entry.pcsx2 = object.value(QStringLiteral("pcsx2")).toBool();
    entry.includesDumps = object.value(QStringLiteral("includes_dumps")).toBool();
}

bool validVersion(const QString &version)
{
    static const QRegularExpression pattern(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,39}$"));
    return pattern.match(version).hasMatch();
}

// Phones get one column: filters as drop-down lists, and the mod list and a mod's details as pages of their own.
#ifdef Q_OS_ANDROID
constexpr bool phone = true;
#else
constexpr bool phone = false;
#endif

// A finger-sized check box. Sized through the style, not a style sheet: an ::indicator rule makes Qt draw the highlighted
// row's check mark over its text.
struct LargeCheckStyle : QProxyStyle {
    int pixelMetric(PixelMetric metric, const QStyleOption *option, const QWidget *widget) const override
    {
        if (metric == PM_IndicatorWidth || metric == PM_IndicatorHeight)
            return 26;
        return QProxyStyle::pixelMetric(metric, option, widget);
    }
};

// Phones scroll by dragging a finger across the content (Qt's widgets otherwise scroll only by their scroll bars).
void fingerScrolling(QAbstractScrollArea *area)
{
    if (!phone)
        return;
    if (auto *view = qobject_cast<QAbstractItemView *>(area)) {
        view->setVerticalScrollMode(QAbstractItemView::ScrollPerPixel);
        view->setHorizontalScrollMode(QAbstractItemView::ScrollPerPixel);
    }
    QScroller::grabGesture(area->viewport(), QScroller::LeftMouseButtonGesture);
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

struct LocalCatalog {
    QList<CatalogEntry> mods;
    QStringList errors;
    qsizetype remaining = 0;
};

struct InstallRequest {
    QString folder;
    QString operation;
    CatalogEntry entry;
    std::shared_ptr<QTemporaryDir> archive;
    QString converter;
    QString disc;
    QString dumps;
    QString carPort;
    // Cars of the other game's disc (gtcarport's labels), converted with this game's disc (`disc`) for donors.
    QStringList discCars;
    bool discCourses = false; // discCars are courses
    QString otherDisc;
    // One of several updates: called at its end with whether it worked, and nothing is asked that can be left out.
    std::function<void(bool)> done;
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
        resize(1120, 720);
        setStyleSheet(desktopTheme());
        auto *body = new QWidget(this);
        body->setObjectName(QStringLiteral("workspace"));
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(0);
        // Phones: the window never grows past the screen to fit its contents (it would be drawn shifted from where
        // touches land); pages scroll instead.
        if (phone) {
            layout->setSizeConstraint(QLayout::SetNoConstraint);
            body->setMinimumSize(1, 1);
        }

        auto *topbar = new QWidget(body);
        topbar->setObjectName(QStringLiteral("topbar"));
        auto *header = new QHBoxLayout(topbar);
        header->setContentsMargins(phone ? 14 : 22, phone ? 8 : 10, phone ? 14 : 22, phone ? 8 : 10);
        header->addWidget(label(QStringLiteral("GT"), "brandMark", topbar));
        header->addWidget(label(QStringLiteral("MOD MANAGER"), "brandName", topbar));
        header->addStretch();
        auto *refresh = new QPushButton(phone ? QStringLiteral("Refresh") : QStringLiteral("Refresh catalog"), topbar);
        header->addWidget(refresh);
        layout->addWidget(topbar);
        account_ = new AccountPanel(origin_, this);
        stats_ = [this](const QHash<QString, QLabel *> &counts) { loadSettingsStats(counts); };

        // Sections on every platform: Mods and Installed share the mod list and details; Discs holds the disc
        // converters; More holds the game folders, Upload, Settings and support. Phones show them as a bar along the
        // bottom, desktops as a column on the left. Desktops also have Hybrid and INI Editor, which edit the car files in
        // the mods folder (Android reaches that folder only through the game's documents provider).
        sections_ = new QStackedWidget(body);
        sections_->addWidget(buildCatalogPage(sections_));
        sections_->addWidget(buildDiscsPage(sections_));
        sections_->addWidget(buildMorePage(sections_));
        if (!phone) {
            hybrid_ = new HybridPage(carServices(), sections_);
            iniEditor_ = new IniEditorPage(carServices(), sections_);
            sections_->addWidget(hybrid_);
            sections_->addWidget(iniEditor_);
        }
        auto *navigation = new QWidget(body);
        navigation->setObjectName(QStringLiteral("navigation"));
        QBoxLayout *tabs = phone ? static_cast<QBoxLayout *>(new QHBoxLayout(navigation)) : new QVBoxLayout(navigation);
        tabs->setContentsMargins(phone ? 6 : 12, phone ? 6 : 16, phone ? 6 : 12, phone ? 6 : 12);
        tabs->setSpacing(phone ? 4 : 6);
        const auto tab = [this, navigation, tabs](const QString &text, const QString &hint) {
            auto *button = new QPushButton(text, navigation);
            button->setObjectName(QStringLiteral("navTab"));
            button->setCheckable(true);
            button->setToolTip(hint);
            button->setAccessibleName(hint);
            tabs->addWidget(button, phone ? 1 : 0);
            return button;
        };
        discoverTab_ = tab(QStringLiteral("Mods"), QStringLiteral("Find and download mods"));
        installedTab_ = tab(QStringLiteral("Installed"), QStringLiteral("Mods installed by GT Mod Manager"));
        discsTab_ = tab(QStringLiteral("Discs"), QStringLiteral("Cars and courses from your Gran Turismo discs"));
        if (!phone) {
            hybridTab_ = tab(QStringLiteral("Hybrid"), QStringLiteral("Build cars with the engines, sounds and drivetrains of others"));
            iniTab_ = tab(QStringLiteral("INI Editor"), QStringLiteral("Edit car files, or make a new car"));
            connect(hybridTab_, &QPushButton::clicked, this, [this] { showSection(3); });
            connect(iniTab_, &QPushButton::clicked, this, [this] { showSection(4); });
        }
        moreTab_ = tab(QStringLiteral("More"), QStringLiteral("Game folders, upload, settings and support"));
        connect(discoverTab_, &QPushButton::clicked, this, [this] { showSection(0, false); });
        connect(installedTab_, &QPushButton::clicked, this, [this] { showSection(0, true); });
        connect(discsTab_, &QPushButton::clicked, this, [this] { showSection(1); });
        connect(moreTab_, &QPushButton::clicked, this, [this] { showSection(2); });
        discoverTab_->setChecked(true);
        if (phone) {
            navigation->setStyleSheet(QStringLiteral("QWidget#navigation { border-top: 1px solid #2b3140; }"
                                                     "QPushButton#navTab { text-align: center; padding: 11px 4px; }"));
            layout->addWidget(sections_, 1);
            layout->addWidget(navigation);
        } else {
            navigation->setFixedWidth(176);
            tabs->addStretch();
            auto *support = new QPushButton(QStringLiteral("Support This App"), navigation);
            support->setToolTip(QStringLiteral("Ways to support the app, the mod repository and gtmods.site"));
            connect(support, &QPushButton::clicked, this, [this] { account_->showSettings(this, stats_, false, true); });
            tabs->addWidget(support);
            auto *workspace = new QHBoxLayout();
            workspace->setSpacing(0);
            workspace->addWidget(navigation);
            workspace->addWidget(sections_, 1);
            layout->addLayout(workspace, 1);
        }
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
        connect(game_, &QListWidget::currentRowChanged, this, [this] { chooseGameFilter(); });
        connect(category_, &QListWidget::currentRowChanged, this, [this](int row) { chooseCategory(row); });
        connect(refresh, &QPushButton::clicked, this, [this] { loadCategories(); loadCatalog(); checkUpdates(); });
        connect(more_, &QPushButton::clicked, this, [this] { loadCatalog(true); });
        connect(list_, &QListWidget::currentRowChanged, this, [this] { selectMod(); });
        connect(versions_, &QComboBox::currentIndexChanged, this, [this] { showRelease(); });
        connect(fetch_, &QPushButton::clicked, this, [this] { download(); });
        connect(install_, &QPushButton::clicked, this, [this] { installRelease(); });
        connect(installGt3_, &QPushButton::clicked, this, [this] { installCarsForGt3(); });
        connect(uninstallGt3_, &QPushButton::clicked, this, [this] { uninstallCarsFromGt3(); });
        connect(rollback_, &QPushButton::clicked, this, [this] { changeInstalled(QStringLiteral("rollback")); });
        connect(uninstall_, &QPushButton::clicked, this, [this] { changeInstalled(QStringLiteral("uninstall")); });
        connect(rename_, &QPushButton::clicked, this, [this] { renameSet(); });
        connect(cancel_, &QPushButton::clicked, this, [this] {
            if (downloadReply_) {
                downloadReply_->abort();
            }
        });
        more_->hide();
        showRelease();
        loadCatalog();
        loadCategories();
        // Newer versions of the installed mods: looked for now, with Refresh, and every few hours while the app is open.
        checkUpdates();
        auto *updateTimer = new QTimer(this);
        updateTimer->setInterval(6 * 60 * 60 * 1000);
        connect(updateTimer, &QTimer::timeout, this, [this] { checkUpdates(); });
        updateTimer->start();
    }

protected:
    void closeEvent(QCloseEvent *event) override
    {
        if (installerBusy_) {
            statusBar()->showMessage(QStringLiteral("Wait for the mod changes to finish before closing."));
            event->ignore();
            return;
        }
        if (iniEditor_ && !iniEditor_->confirmLeave()) {
            event->ignore();
            return;
        }
        QMainWindow::closeEvent(event);
    }

private:
    // A site mod's game as the site names it: GT4 Revisited's mods also work with GT4 SpecII Revisited.
    static QString catalogGameLabel(const QString &game)
    {
        return game == QStringLiteral("gt4r") ? QStringLiteral("GT4-Revisited/GT4 SpecII Revisited") : gameProfile(game).label;
    }

    void loadSettingsStats(const QHash<QString, QLabel *> &counts)
    {
        for (auto row = counts.cbegin(); row != counts.cend(); ++row) {
            const QPointer<QLabel> label = row.value();
            const QString game = row.key();
            const QString folder = gameFolder(game, false);
            if (folder.isEmpty()) { label->setText(QStringLiteral("0 (game folder not set)")); continue; }
            if (!installer_.available() || installerBusy_) { label->setText(QStringLiteral("Unavailable while installer is busy")); continue; }
            installer_.run(folder, {}, [label, game](int code, const QJsonObject &result, const QString &) {
                if (!label) return;
                if (code != 0) { label->setText(QStringLiteral("Could not read installed mods")); return; }
                int count = 0;
                for (const auto &value : result.value(QStringLiteral("installed")).toArray())
                    if (value.toObject().value(QStringLiteral("key")).toString().startsWith(game + u'-')) ++count;
                label->setText(QString::number(count));
            });
        }
    }

    // Mods and Installed: the filters, the search box, the mod list and the selected mod's details.
    QWidget *buildCatalogPage(QWidget *parent)
    {
        auto *page = new QWidget(parent);
        auto *row = new QHBoxLayout(page);
        row->setContentsMargins(0, 0, 0, 0);
        row->setSpacing(0);
        auto *filters = buildFilters(page);
        row->addWidget(filters);
        auto *main = new QWidget(page);
        auto *content = new QVBoxLayout(main);
        content->setContentsMargins(phone ? 10 : 20, phone ? 10 : 20, phone ? 10 : 20, phone ? 8 : 14);
        content->setSpacing(phone ? 8 : 12);
        QWidget *phoneFilters = nullptr;
        if (phone) {
            filters->hide();
            phoneFilters = new QWidget(main);
            auto *filterRow = buildPhoneFilters(phoneFilters);
            filterRow->setContentsMargins(0, 0, 0, 0);
            phoneFilters->setLayout(filterRow);
            content->addWidget(phoneFilters);
        }
        // Shown over the mod list while installed mods have newer versions; opens Installed.
        updateNotice_ = new QPushButton(main);
        updateNotice_->setObjectName(QStringLiteral("updateNotice"));
        updateNotice_->hide();
        connect(updateNotice_, &QPushButton::clicked, this, [this] { showSection(0, true); });
        content->addWidget(updateNotice_);
        auto *hero = new QFrame(main);
        hero->setObjectName(QStringLiteral("hero"));
        auto *intro = new QVBoxLayout(hero);
        intro->setContentsMargins(16, 13, 16, 13);
        viewTitle_ = label(QStringLiteral("Discover mods"), "pageTitle", hero);
        intro->addWidget(viewTitle_);
        viewTitle_->setVisible(!phone);
        search_ = new QLineEdit(hero);
        search_->setPlaceholderText(QStringLiteral("Search mods"));
        search_->setAccessibleName(QStringLiteral("Search mods"));
        search_->setMaxLength(80);
        // Phones: the search box takes the focus (and opens the keyboard) only when tapped. Focus moved into it by
        // the app asks Android for the keyboard and leaves the window drawn shifted from where touches land.
        if (phone)
            search_->setFocusPolicy(Qt::ClickFocus);
        intro->addWidget(search_);
        content->addWidget(hero);

        auto *columns = new QSplitter(Qt::Horizontal, main);
        columns->setChildrenCollapsible(false);
        auto *pages = new QStackedWidget(main);
        QWidget *columnsParent = phone ? static_cast<QWidget *>(pages) : columns;
        auto *catalog = new QFrame(columnsParent);
        catalog->setObjectName(QStringLiteral("panel"));
        auto *catalogLayout = new QVBoxLayout(catalog);
        listTitle_ = label(QStringLiteral("Latest modifications"), "sectionTitle", catalog);
        auto *listHeader = new QHBoxLayout();
        listHeader->addWidget(listTitle_, 1);
        // Validate: shown under Installed (desktop; Android's mods folder is not a folder this app reads directly).
        validate_ = new QPushButton(QStringLiteral("Validate…"), catalog);
        validate_->setAccessibleName(QStringLiteral("Validate installed mods"));
        validate_->setToolTip(QStringLiteral("Check some or all installed mods for problems that stop the game loading them"));
        validate_->hide();
        connect(validate_, &QPushButton::clicked, this, [this] { chooseModsToValidate(); });
        updateAll_ = new QPushButton(QStringLiteral("Update all"), catalog);
        updateAll_->setObjectName(QStringLiteral("updateAll"));
        updateAll_->setToolTip(QStringLiteral("Install the newest version of every mod that has one"));
        updateAll_->hide();
        connect(updateAll_, &QPushButton::clicked, this, [this] { updateAllMods(); });
        listHeader->addWidget(updateAll_);
        listHeader->addWidget(validate_);
        catalogLayout->addLayout(listHeader);
        list_ = new QListWidget(catalog);
        list_->setObjectName(QStringLiteral("catalog"));
        list_->setAccessibleName(QStringLiteral("Approved mods"));
        list_->setWordWrap(true);
        fingerScrolling(list_);
        catalogLayout->addWidget(list_, 1);
        more_ = new QPushButton(QStringLiteral("Load more"), catalog);
        catalogLayout->addWidget(more_);
        if (phone) {
            // A tapped mod opens its details; Back returns to the list.
            columns->hide();
            pages_ = pages;
            pages->addWidget(catalog);
            // The details scroll: the pages stack is as tall as its tallest page, and a window taller than the screen
            // is drawn shifted from where touches land.
            auto *detailsScroll = new QScrollArea(pages);
            detailsScroll->setWidgetResizable(true);
            detailsScroll->setFrameShape(QFrame::NoFrame);
            detailsScroll->setStyleSheet(QStringLiteral("QScrollArea { background: transparent; border: 0; }"));
            detailsScroll->setWidget(buildDetails(detailsScroll));
            fingerScrolling(detailsScroll);
            pages->addWidget(detailsScroll);
            content->addWidget(pages, 1);
            connect(list_, &QListWidget::itemClicked, this, [pages] { pages->setCurrentIndex(1); });
            // A mod's details get the whole height: the filters and search box hide until Back. (Taller than the
            // screen, the window is drawn shifted from where touches land.)
            connect(pages, &QStackedWidget::currentChanged, this, [this, phoneFilters, hero](int page) {
                phoneFilters->setVisible(page == 0);
                hero->setVisible(page == 0);
                if (page == 0)
                    list_->setFocus();
            });
        } else {
            pages->hide();
            columns->addWidget(catalog);
            columns->addWidget(buildDetails(columns));
            columns->setStretchFactor(0, 1);
            columns->setStretchFactor(1, 2);
            columns->setSizes({300, 530});
            content->addWidget(columns, 1);
        }
        row->addWidget(main, 1);
        return page;
    }

    // The game and category lists: a column beside the mod list on desktops. Phones show them as drop-down lists
    // (buildPhoneFilters) and keep these, hidden, as the filters' state.
    QWidget *buildFilters(QWidget *parent)
    {
        auto *sidebar = new QWidget(parent);
        sidebar->setObjectName(QStringLiteral("sidebar"));
        sidebar->setFixedWidth(204);
        auto *filters = new QVBoxLayout(sidebar);
        filters->setContentsMargins(12, 20, 12, 12);
        filters->addWidget(label(QStringLiteral("GAMES"), "sectionLabel", sidebar));
        game_ = new QListWidget(sidebar);
        game_->setObjectName(QStringLiteral("filters"));
        game_->setAccessibleName(QStringLiteral("Game filter"));
        addFilter(game_, QStringLiteral("All games"));
        for (const QString &key : gameKeys()) {
            addFilter(game_, gameProfile(key).label, key);
            if (key == QStringLiteral("gt4r")) // as on the site: GT4 Revisited's mods play in SpecII too
                game_->item(game_->count() - 1)->setToolTip(QStringLiteral("Also works with GT4 SpecII Revisited"));
        }
        game_->setCurrentRow(0);
        game_->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        game_->setVerticalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        // As tall as its rows, which the style sheet and the font decide.
        const auto fit = [this] { game_->setFixedHeight(qMax(26, game_->sizeHintForRow(0)) * game_->count() + 2 * game_->frameWidth() + 2); };
        fit();
        QTimer::singleShot(0, game_, fit);
        filters->addWidget(game_);

        filters->addWidget(label(QStringLiteral("CATEGORIES"), "sectionLabel", sidebar));
        category_ = new QListWidget(sidebar);
        category_->setObjectName(QStringLiteral("filters"));
        category_->setAccessibleName(QStringLiteral("Category filter"));
        // The site's categories, as last fetched (loadCategories), so the list shows them before the site answers and
        // offline; the built-in ones before the first fetch.
        setCategories(QJsonDocument::fromJson(QSettings().value(QStringLiteral("catalog/filters")).toByteArray()).object());
        filters->addWidget(category_, 1);
        return sidebar;
    }

    // Phones: the game and category lists as drop-down lists.
    QLayout *buildPhoneFilters(QWidget *parent)
    {
        auto *filters = new QHBoxLayout();
        for (QListWidget *list : {game_, category_}) {
            auto *choice = new QComboBox(parent);
            choice->setAccessibleName(list->accessibleName());
            for (int i = 0; i < list->count(); ++i)
                choice->addItem(list->item(i)->text());
            choice->setCurrentIndex(list->currentRow());
            connect(choice, &QComboBox::currentIndexChanged, list, [list](int row) { list->setCurrentRow(row); });
            connect(list, &QListWidget::currentRowChanged, choice, &QComboBox::setCurrentIndex);
            filters->addWidget(choice, 1);
            if (list == category_)
                phoneCategory_ = choice;
        }
        return filters;
    }

    // A scrolling page of panels, for the Discs and More sections.
    QVBoxLayout *scrollingPage(QWidget *parent, QWidget *&page, const QString &title, const QString &intro)
    {
        auto *scroll = new QScrollArea(parent);
        scroll->setWidgetResizable(true);
        scroll->setFrameShape(QFrame::NoFrame);
        scroll->setStyleSheet(QStringLiteral("QScrollArea { background: #101218; border: 0; }"));
        auto *inner = new QWidget(scroll);
        inner->setObjectName(QStringLiteral("workspace"));
        scroll->setWidget(inner);
        auto *column = new QVBoxLayout(inner);
        column->setContentsMargins(phone ? 10 : 20, phone ? 12 : 20, phone ? 10 : 20, phone ? 10 : 14);
        column->setSpacing(12);
        auto *heading = label(title, phone ? "sectionTitle" : "pageTitle", inner);
        column->addWidget(heading);
        auto *about = label(intro, "muted", inner);
        about->setWordWrap(true);
        column->addWidget(about);
        fingerScrolling(scroll);
        page = scroll;
        return column;
    }

    // A titled panel with a line of explanation, inside a scrolling page.
    QVBoxLayout *panel(QVBoxLayout *column, const QString &title, const QString &text)
    {
        auto *frame = new QFrame(column->parentWidget());
        frame->setObjectName(QStringLiteral("panel"));
        auto *box = new QVBoxLayout(frame);
        box->setContentsMargins(14, 12, 14, 14);
        box->setSpacing(8);
        box->addWidget(label(title, "sectionTitle", frame));
        if (!text.isEmpty()) {
            auto *about = label(text, "muted", frame);
            about->setWordWrap(true);
            box->addWidget(about);
        }
        column->addWidget(frame);
        return box;
    }

    QWidget *buildDiscsPage(QWidget *parent)
    {
        QWidget *page = nullptr;
        auto *column = scrollingPage(parent, page, QStringLiteral("Disc cars and courses"),
            QStringLiteral("Bring cars and courses from your own Gran Turismo 3 and 4 discs into the Revisited games. The app reads "
                           "your disc images; nothing is downloaded."));
        auto *cars = panel(column, QStringLiteral("Disc cars"),
            QStringLiteral("Choose the cars to convert. Cars already installed stay; new ones are added beside them."));
        const auto add = [this](QVBoxLayout *box, const QString &text, const QString &hint, auto action) {
            auto *button = new QPushButton(text, box->parentWidget());
            button->setToolTip(hint);
            button->setAccessibleName(text);
            connect(button, &QPushButton::clicked, this, action);
            box->addWidget(button);
        };
        add(cars, QStringLiteral("GT3 cars for GT4 Revisited"),
            QStringLiteral("Choose cars from your Gran Turismo 3 disc and install them in GT4 Revisited"),
            [this] { chooseDiscCars(QStringLiteral("gt4r")); });
#ifndef Q_OS_ANDROID
        add(cars, QStringLiteral("GT3 cars for GT4 SpecII Revisited"),
            QStringLiteral("Choose cars from your Gran Turismo 3 disc and install them in GT4 SpecII Revisited"),
            [this] { chooseDiscCars(QStringLiteral("specii")); });
#endif
        add(cars, QStringLiteral("GT4 cars for GT3 Revisited"),
            QStringLiteral("Choose cars from your Gran Turismo 4 disc and install them in GT3 Revisited"),
            [this] { chooseDiscCars(QStringLiteral("gt3r")); });
        auto *courses = panel(column, QStringLiteral("Disc courses"),
            QStringLiteral("Race on Gran Turismo 4's courses in GT3 Revisited's custom races and Event creator."));
        add(courses, QStringLiteral("GT4 courses for GT3 Revisited"),
            QStringLiteral("Choose courses from your Gran Turismo 4 disc and install them in GT3 Revisited"),
            [this] { chooseDiscCars(QStringLiteral("gt3r"), true); });
        // The disc images the converters use: changed at any time (another region's disc), or asked for every time.
        auto *discs = panel(column, QStringLiteral("Disc images"),
            QStringLiteral("The app remembers the disc images you choose. Pick another, such as another region's disc, here."));
        for (const QString &key : discGameKeys()) {
            const QString game = discTitle(key);
            add(discs, QStringLiteral("Choose %1 disc…").arg(game), QStringLiteral("Choose your %1 disc image").arg(game), [this, key, game] {
                const QString chosen = chooseDisc(key, QStringLiteral("Choose your %1 disc image").arg(game));
                if (!chosen.isEmpty())
                    statusBar()->showMessage(QStringLiteral("%1 disc: %2").arg(game, discName(chosen)));
            });
        }
        auto *askEach = new QCheckBox(QStringLiteral("Ask for the disc every time"), discs->parentWidget());
        askEach->setChecked(QSettings().value(QStringLiteral("discs/askEveryTime"), false).toBool());
        connect(askEach, &QCheckBox::toggled, this, [](bool on) { QSettings().setValue(QStringLiteral("discs/askEveryTime"), on); });
        discs->addWidget(askEach);
        column->addStretch();
        return page;
    }

    QWidget *buildMorePage(QWidget *parent)
    {
        QWidget *page = nullptr;
        auto *column = scrollingPage(parent, page, QStringLiteral("More"),
            QStringLiteral("Game folders, sharing your own mods, settings and support."));
        auto *folders = panel(column, QStringLiteral("Game folders"),
            QStringLiteral("Open a game's mods folder, or change where the app looks for it."));
        // Players who keep a game's mods folder somewhere else (another drive, a portable copy) choose it with Change.
        for (const QString &key : gameKeys()) {
            auto *folderRow = new QHBoxLayout();
            auto *open = new QPushButton(gameProfile(key).label, folders->parentWidget());
            open->setAccessibleName(QStringLiteral("%1 mods folder").arg(gameProfile(key).label));
            connect(open, &QPushButton::clicked, this, [this, key] { openGameFolder(key); });
            folderRow->addWidget(open, 1);
            auto *change = new QPushButton(QStringLiteral("Change…"), folders->parentWidget());
            change->setAccessibleName(QStringLiteral("Change the %1 mods folder").arg(gameProfile(key).label));
            change->setToolTip(QStringLiteral("Choose where %1 keeps its mods").arg(gameProfile(key).label));
            connect(change, &QPushButton::clicked, this, [this, key] { changeGameFolder(key); });
            folderRow->addWidget(change);
            folders->addLayout(folderRow);
        }
#ifndef Q_OS_ANDROID
        // One folder for both GT4 games: which of them its mods are installed and checked for.
        sharedGt4_ = new QWidget(folders->parentWidget());
        auto *sharedRow = new QHBoxLayout(sharedGt4_);
        sharedRow->setContentsMargins(0, 4, 0, 0);
        auto *sharedText = label(QStringLiteral("The two GT4 games share a mods folder. Install and check its mods for"), "muted", sharedGt4_);
        sharedText->setWordWrap(true);
        sharedRow->addWidget(sharedText, 1);
        sharedChoice_ = new QComboBox(sharedGt4_);
        sharedChoice_->setObjectName(QStringLiteral("sharedGt4"));
        sharedChoice_->setAccessibleName(QStringLiteral("GT4 game of the shared mods folder"));
        for (const QString &key : {QStringLiteral("gt4r"), QStringLiteral("specii")})
            sharedChoice_->addItem(gameProfile(key).label, key);
        connect(sharedChoice_, &QComboBox::activated, this, [this] {
            QSettings().setValue(QStringLiteral("games/sharedGt4"), sharedChoice_->currentData());
            refreshInstalled();
        });
        sharedRow->addWidget(sharedChoice_);
        folders->addWidget(sharedGt4_);
#endif
        auto *share = panel(column, QStringLiteral("Share a mod"),
            QStringLiteral("Submit a car, bike or other mod to gtmods.site. Submissions are checked before they appear."));
        auto *upload = new QPushButton(QStringLiteral("Upload a mod"), share->parentWidget());
        upload->setObjectName(QStringLiteral("uploadButton"));
        connect(upload, &QPushButton::clicked, this, [this] { account_->showUpload(this, stats_); });
        share->addWidget(upload);
        auto *setup = panel(column, QStringLiteral("Settings"),
            QStringLiteral("Your gtmods.site account, installed mod counts and the app's version."));
        auto *settings = new QPushButton(QStringLiteral("Settings"), setup->parentWidget());
        settings->setObjectName(QStringLiteral("settingsButton"));
        connect(settings, &QPushButton::clicked, this, [this] { account_->showSettings(this, stats_); });
        setup->addWidget(settings);
        auto *help = panel(column, QStringLiteral("Support"),
            QStringLiteral("The app, the mod repository and gtmods.site run on donations and sponsorship."));
        auto *support = new QPushButton(QStringLiteral("Support This App"), help->parentWidget());
        connect(support, &QPushButton::clicked, this, [this] { account_->showSettings(this, stats_, false, true); });
        help->addWidget(support);
        column->addStretch();
        return page;
    }

    // What the Hybrid and INI Editor pages use of this window.
    CarServices carServices()
    {
        CarServices services;
        services.modsFolder = [this](const QString &game, bool choose) { return gameFolder(game, choose); };
        services.specs = [this](const QString &game, bool ask, CarServices::SpecsDone done) { carSpecs(game, ask, std::move(done)); };
        services.save = [this](const QString &folder, const QString &mod, const QString &file, const QString &source,
                               std::function<void(const QString &)> done) {
            if (installerBusy_ || !installer_.available()) {
                done(installerBusy_ ? QStringLiteral("Wait for the mod changes to finish first.") :
                                      QStringLiteral("The mod installer is missing from this installation."));
                return;
            }
            installerBusy_ = true;
            updateDownloadActions();
            installer_.run(folder, {QStringLiteral("-operation"), QStringLiteral("edit"), QStringLiteral("-folder"), mod,
                    QStringLiteral("-file"), file, QStringLiteral("-source"), source},
                [this, done](int code, const QJsonObject &, const QString &error) {
                    installerBusy_ = false;
                    updateDownloadActions();
                    done(code == 0 ? QString() : error.isEmpty() ? QStringLiteral("The mod installer failed.") : error);
                });
        };
        services.pictures = [this](const QString &car, const QString &folder, const QString &name, std::function<void(const QString &)> done) {
            QStringList arguments{QStringLiteral("pictures")};
            if (car.endsWith(QStringLiteral(".glb"), Qt::CaseInsensitive)) {
                arguments << QStringLiteral("glb") << car;
            } else {
                const QString disc = knownDisc(QStringLiteral("gt3r"));
                if (disc.isEmpty()) {
                    done(QStringLiteral("No GT3 disc image is chosen."));
                    return;
                }
                arguments << QStringLiteral("gt3") << disc << car;
            }
            installer_.runCarPort(arguments << folder << name, [done](int code, const QString &, const QString &errors) {
                done(code == 0 ? QString() : errors.trimmed().isEmpty() ? QStringLiteral("The converter failed.") : errors.trimmed());
            });
        };
        services.gameRunning = [](const QString &game) { return gameProfile(game).running(); };
        services.status = [this](const QString &text) { statusBar()->showMessage(text); };
        services.edit = [this](const QString &game, const QString &path) {
            showSection(4);
            iniEditor_->open(game, path);
        };
        return services;
    }

    // A game's disc image without asking for one: the one chosen before, else the one the game last opened.
    QString knownDisc(const QString &game)
    {
        if (!discGameKeys().contains(game))
            return {};
        const QSettings settings;
        for (const QString &key : discSettings(game))
            if (const QString disc = settings.value(key).toString(); !disc.isEmpty() && QFileInfo(disc).isFile())
                return disc;
        // (GT4 SpecII Revisited's config.ini is GT4 Revisited's too: its disc is the one of the game the player plays.)
        const bool gt4 = game == QStringLiteral("specii") || game == QStringLiteral("gt4r");
        const QString mods = gt4 && gt4FolderShared() && sharedGt4Game() != game ? QString() : gameFolder(game, false);
        if (mods.isEmpty())
            return {};
        const QSettings config(QDir(mods).absoluteFilePath(QStringLiteral("../config.ini")), QSettings::IniFormat);
        const QString used = config.value(QStringLiteral("game/disc")).toString();
        return QFileInfo(used).isFile() && !settings.value(QStringLiteral("discs/rejected")).toStringList().contains(used) ? used : QString();
    }

    // The figures of a disc's cars (gtcarport specs), read once per disc while the app runs.
    void carSpecs(const QString &game, bool ask, CarServices::SpecsDone done)
    {
        const QString title = game == QStringLiteral("gt3r") ? QStringLiteral("Choose your Gran Turismo 3 disc image") :
                                                               QStringLiteral("Choose your Gran Turismo 4 disc image");
        QString disc = knownDisc(game);
        if (disc.isEmpty() && ask)
            disc = chooseDisc(game, title);
        if (disc.isEmpty()) {
            done({}, {});
            return;
        }
        if (const auto known = carSpecs_.constFind(disc); known != carSpecs_.constEnd()) {
            done(*known, {});
            return;
        }
        auto &waiting = specsWaiting_[disc];
        waiting.append(std::move(done));
        if (waiting.size() > 1)
            return;
        installer_.runCarPort({QStringLiteral("specs"), game == QStringLiteral("gt3r") ? QStringLiteral("gt3") : QStringLiteral("gt4"), disc},
            [this, disc, game](int code, const QString &output, const QString &errors) {
                const QList<CarSpec> cars = code == 0 ? parseCarSpecs(output) : QList<CarSpec>();
                QString error;
                if (!cars.isEmpty()) {
                    carSpecs_.insert(disc, cars);
                } else {
                    error = QStringLiteral("Could not read the cars of %1. %2").arg(discName(disc), errors.trimmed());
                    if (installer_.carPortProgram().isEmpty())
                        error = QStringLiteral("The gtcarport converter is missing from this installation.");
                    else if (game != QStringLiteral("specii")) // (it plays patched discs that the converter cannot read)
                        forgetDisc(disc);
                }
                for (const auto &finish : specsWaiting_.take(disc))
                    finish(cars, error);
            });
    }

    void showSection(int section, bool installed = false)
    {
        discoverTab_->setChecked(section == 0 && !installed);
        installedTab_->setChecked(section == 0 && installed);
        discsTab_->setChecked(section == 1);
        moreTab_->setChecked(section == 2);
        if (hybridTab_)
            hybridTab_->setChecked(section == 3);
        if (iniTab_)
            iniTab_->setChecked(section == 4);
        sections_->setCurrentIndex(section);
        if (section == 3)
            hybrid_->activate();
        else if (section == 4)
            iniEditor_->activate();
        if (sharedGt4_ && section == 2) {
            sharedGt4_->setVisible(gt4FolderShared());
            sharedChoice_->setCurrentIndex(sharedChoice_->findData(sharedGt4Game()));
        }
        if (section == 0)
            changeView(installed);
    }

    QWidget *buildDetails(QWidget *parent)
    {
        auto *panel = new QFrame(parent);
        panel->setObjectName(QStringLiteral("panel"));
        auto *layout = new QVBoxLayout(panel);
        layout->setContentsMargins(14, 14, 14, 12);
        if (phone) {
            auto *back = new QPushButton(QStringLiteral("‹ Back to mods"), panel);
            connect(back, &QPushButton::clicked, this, [this] { pages_->setCurrentIndex(0); });
            layout->addWidget(back, 0, Qt::AlignLeft);
        }
        title_ = label(QStringLiteral("Select a mod"), "modTitle", panel);
        title_->setWordWrap(true);
        meta_ = label({}, "muted", panel);
        meta_->setWordWrap(true);
        layout->addWidget(title_);
        layout->addWidget(meta_);
        pictures_ = new QWidget(panel);
        auto *pictureRow = new QHBoxLayout(pictures_);
        pictureRow->setContentsMargins(0, 0, 0, 0);
        screenshot_ = label({}, "screenshot", pictures_);
        screenshot_->setAlignment(Qt::AlignCenter);
        screenshot_->setMinimumWidth(1); // the panel can still be made narrower than the picture
        auto pictureButton = [this](const QString &text, const char *name, const QString &description, int step) {
            auto *button = new QPushButton(text, pictures_);
            button->setObjectName(QLatin1String(name));
            button->setAccessibleName(description);
            button->setToolTip(description);
            button->setFixedWidth(pictureButtonWidth);
            connect(button, &QPushButton::clicked, this, [this, step] { showPicture(picture_ + step); });
            return button;
        };
        previousPicture_ = pictureButton(QStringLiteral("‹"), "previousPicture", QStringLiteral("Previous picture"), -1);
        nextPicture_ = pictureButton(QStringLiteral("›"), "nextPicture", QStringLiteral("Next picture"), 1);
        pictureRow->addWidget(previousPicture_);
        pictureRow->addWidget(screenshot_, 1);
        pictureRow->addWidget(nextPicture_);
        pictureCount_ = label({}, "pictureCount", panel);
        pictureCount_->setAlignment(Qt::AlignCenter);
        screenshot_->hide();
        pictures_->hide();
        pictureCount_->hide();
        layout->addWidget(pictures_);
        layout->addWidget(pictureCount_);
        details_ = new QPlainTextEdit(panel);
        details_->setObjectName(QStringLiteral("modDetails"));
        details_->setReadOnly(true);
        details_->setAccessibleName(QStringLiteral("Mod description and release notes"));
        fingerScrolling(details_);
        layout->addWidget(details_, 1);

        auto *actions = new QHBoxLayout();
        actions->addWidget(label(QStringLiteral("Version"), "muted", panel));
        versions_ = new QComboBox(panel);
        versions_->setObjectName(QStringLiteral("modVersions"));
        versions_->setAccessibleName(QStringLiteral("Mod versions"));
        actions->addWidget(versions_, 1);
        fetch_ = new QPushButton(QStringLiteral("Download ZIP"), panel);
        fetch_->setObjectName(QStringLiteral("download"));
        cancel_ = new QPushButton(QStringLiteral("Cancel download"), panel);
        layout->addLayout(actions);
        auto *transfers = phone ? new QHBoxLayout() : actions;
        transfers->addWidget(fetch_);
        transfers->addWidget(cancel_);
        if (phone)
            layout->addLayout(transfers);

        installedStatus_ = label({}, "muted", panel);
        installedStatus_->setWordWrap(true);
        layout->addWidget(installedStatus_);
        auto *manage = new QHBoxLayout();
        install_ = new QPushButton(QStringLiteral("Install version"), panel);
        rollback_ = new QPushButton(QStringLiteral("Roll back"), panel);
        uninstall_ = new QPushButton(QStringLiteral("Uninstall"), panel);
        rename_ = new QPushButton(QStringLiteral("Rename folder"), panel);
        rename_->setToolTip(QStringLiteral("Gives this set of disc cars or courses a folder name of your own. It stays installed as its own "
                                           "group; the next import from the disc starts a new folder."));
        rename_->setVisible(false);
        installGt3_ = new QPushButton(QStringLiteral("Install for GT3 Revisited"), panel);
        uninstallGt3_ = new QPushButton(QStringLiteral("Uninstall from GT3 Revisited"), panel);
        uninstallGt3_->setToolTip(QStringLiteral("Removes the GT3 Revisited conversion of these cars."));
        uninstallGt3_->setVisible(false);
        installGt3_->setToolTip(QStringLiteral("Converts these GT4 Revisited cars into a GT3 Revisited car mod with your Gran Turismo 3 disc."));
        manage->addWidget(install_, phone ? 1 : 0);
        manage->addWidget(rollback_, phone ? 1 : 0);
        manage->addWidget(uninstall_, phone ? 1 : 0);
        manage->addWidget(rename_, phone ? 1 : 0);
        if (phone) {
            // Rows of their own: the buttons are wide.
            layout->addLayout(manage);
            layout->addWidget(installGt3_);
            manage = new QHBoxLayout();
            manage->addWidget(uninstallGt3_, 1);
        } else {
            manage->addWidget(installGt3_);
            manage->addWidget(uninstallGt3_);
            manage->addStretch();
        }
        layout->addLayout(manage);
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

    // The category filter mirrors the website's sidebar: the categories, then the collections (GT4 Rebadged). Cars and
    // each collection expand into their makes while chosen. Rows carry the filter kind and its slug.
    struct FilterGroup {
        QString slug, label;
        bool collection = false;
        QList<std::pair<QString, QString>> makes; // label, slug
    };
    enum { FilterKindRole = Qt::UserRole + 1 };

    // Takes the site's /api/v1/catalog/filters answer ({categories, collections}); an object without categories gives
    // the built-in ones. Keeps the chosen filters when they are still there.
    void setCategories(const QJsonObject &filters)
    {
        static const QRegularExpression slug(QStringLiteral("^[a-z0-9][a-z0-9-]{0,79}$"));
        const auto groups = [](const QJsonValue &list, bool collection) {
            QList<FilterGroup> out;
            for (const auto &value : list.toArray()) {
                const auto object = value.toObject();
                FilterGroup group;
                group.slug = object.value(QStringLiteral("slug")).toString();
                group.label = object.value(QStringLiteral("label")).toString().trimmed();
                group.collection = collection;
                if (!object.value(QStringLiteral("active")).toBool(true) || !slug.match(group.slug).hasMatch())
                    continue;
                if (group.label.isEmpty())
                    group.label = group.slug;
                for (const auto &make : object.value(QStringLiteral("makes")).toArray()) {
                    const auto m = make.toObject();
                    const QString key = m.value(QStringLiteral("slug")).toString();
                    if (!slug.match(key).hasMatch())
                        continue;
                    const QString title = m.value(QStringLiteral("label")).toString().trimmed();
                    const qint64 count = m.value(QStringLiteral("mod_count")).toInteger();
                    group.makes.append({(title.isEmpty() ? key : title) +
                                        (count > 0 ? QStringLiteral("  (%1)").arg(count) : QString()), key});
                }
                out.append(group);
            }
            return out;
        };
        filterGroups_ = groups(filters.value(QStringLiteral("categories")), false);
        if (filterGroups_.isEmpty()) {
            for (const char *name : {"Textures", "Liveries", "Cars", "Tracks", "Audio", "Gameplay", "Utilities", "Extras"})
                filterGroups_.append({QString::fromLatin1(name).toLower(), QString::fromLatin1(name), false, {}});
        }
        filterGroups_ += groups(filters.value(QStringLiteral("collections")), true);
        // Tourist Trophy: R-Spec has categories of its own, shown while it is the chosen game.
        ttGroups_ = groups(filters.value(QStringLiteral("games")).toObject().value(QStringLiteral("tt-rspec")), false);
        if (ttGroups_.isEmpty())
            ttGroups_ = {{QStringLiteral("bikes"), QStringLiteral("Bikes"), false, {}}, {QStringLiteral("tracks"), QStringLiteral("Tracks"), false, {}},
                         {QStringLiteral("other"), QStringLiteral("Other"), false, {}}};

        if (dropGoneChoices())
            loadCatalog(); // the chosen filter is gone: show the rest
    }

    const QList<FilterGroup> &shownGroups() const
    {
        return filterValue(game_) == QStringLiteral("tt-rspec") ? ttGroups_ : filterGroups_;
    }

    // Another game: its categories, without a choice it does not have.
    void chooseGameFilter()
    {
        dropGoneChoices();
        loadCatalog();
    }

    // Drops chosen filters that are not among the shown categories, and shows those. Whether any was dropped.
    bool dropGoneChoices()
    {
        const FilterGroup *parent = chosenGroup();
        const bool parentGone = parent == nullptr && !(catalogCategory_.isEmpty() && catalogCollection_.isEmpty());
        const bool makeGone = !catalogMake_.isEmpty() && (!parent ||
            std::none_of(parent->makes.cbegin(), parent->makes.cend(), [this](const auto &m) { return m.second == catalogMake_; }));
        if (parentGone)
            catalogCategory_.clear(), catalogCollection_.clear();
        if (parentGone || makeGone)
            catalogMake_.clear();
        showCategories();
        return parentGone || makeGone;
    }

    const FilterGroup *chosenGroup() const
    {
        for (const auto &group : shownGroups()) {
            if (group.collection ? group.slug == catalogCollection_ : (catalogCollection_.isEmpty() && group.slug == catalogCategory_))
                return &group;
        }
        return nullptr;
    }

    // Rebuilds the list (and the phones' drop-down) from the groups and the chosen filters.
    void showCategories()
    {
        const FilterGroup *chosen = chosenGroup();
        int row = 0;
        {
            const QSignalBlocker block(category_);
            category_->clear();
            const auto add = [this](const QString &title, const QString &kind, const QString &key) {
                auto *item = new QListWidgetItem(title, category_);
                item->setData(Qt::UserRole, key);
                item->setData(FilterKindRole, kind);
            };
            add(QStringLiteral("All categories"), QStringLiteral("category"), {});
            for (const auto &group : shownGroups()) {
                add(group.label, group.collection ? QStringLiteral("collection") : QStringLiteral("category"), group.slug);
                if (&group != chosen)
                    continue;
                row = category_->count() - 1;
                for (const auto &[title, key] : group.makes) {
                    add(QStringLiteral("    ") + title, QStringLiteral("make"), key);
                    if (key == catalogMake_)
                        row = category_->count() - 1;
                }
            }
            category_->setCurrentRow(row);
        }
        if (phoneCategory_) {
            const QSignalBlocker block(phoneCategory_);
            phoneCategory_->clear();
            for (int i = 0; i < category_->count(); ++i)
                phoneCategory_->addItem(category_->item(i)->text());
            phoneCategory_->setCurrentIndex(row);
        }
    }

    // A row was clicked: a category or collection replaces the filters (and shows its makes); a make narrows it.
    void chooseCategory(int row)
    {
        const auto *item = category_->item(row);
        if (!item)
            return;
        const QString kind = item->data(FilterKindRole).toString();
        const QString key = item->data(Qt::UserRole).toString();
        if (kind == QStringLiteral("make")) {
            catalogMake_ = key;
        } else {
            catalogCategory_ = kind == QStringLiteral("category") ? key : QString();
            catalogCollection_ = kind == QStringLiteral("collection") ? key : QString();
            catalogMake_.clear();
        }
        // Rebuilt after this signal returns: the list is still delivering the click.
        QTimer::singleShot(0, this, [this] { showCategories(); });
        loadCatalog();
    }

    void loadCategories()
    {
        readResponse(get(endpoint(QStringLiteral("/api/v1/catalog/filters"))), 256 * 1024,
                     [this](QNetworkReply *reply, const QByteArray &data) {
            const auto json = QJsonDocument::fromJson(data);
            if (reply->error() == QNetworkReply::NoError && json.isObject() &&
                !json.object().value(QStringLiteral("categories")).toArray().isEmpty()) {
                QSettings().setValue(QStringLiteral("catalog/filters"), json.toJson(QJsonDocument::Compact));
                setCategories(json.object());
                return;
            }
            // Sites from before makes: the plain category list.
            readResponse(get(endpoint(QStringLiteral("/api/v1/categories"))), 256 * 1024,
                         [this](QNetworkReply *reply, const QByteArray &data) {
                const auto json = QJsonDocument::fromJson(data);
                if (reply->error() != QNetworkReply::NoError || !json.isArray() || json.array().isEmpty())
                    return; // keep the last known list
                const QJsonObject filters{{QStringLiteral("categories"), json.array()}};
                QSettings().setValue(QStringLiteral("catalog/filters"), QJsonDocument(filters).toJson(QJsonDocument::Compact));
                setCategories(filters);
            });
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

    void changeView(bool installed)
    {
        if (installedOnly_ == installed)
            return;
        installedOnly_ = installed;
        search_->setVisible(!installed);
        category_->setEnabled(!installed);
        if (phoneCategory_)
            phoneCategory_->setEnabled(!installed);
        if (pages_)
            pages_->setCurrentIndex(0);
        viewTitle_->setText(installed ? QStringLiteral("Installed mods") : QStringLiteral("Discover mods"));
        listTitle_->setText(installed ? QStringLiteral("Managed installations") : QStringLiteral("Latest modifications"));
#ifndef Q_OS_ANDROID
        validate_->setVisible(installed);
#endif
        showUpdateActions();
        list_->setAccessibleName(installed ? QStringLiteral("Installed mods") : QStringLiteral("Approved mods"));
        entries_.clear();
        list_->clear();
        loadCatalog();
    }

    void loadInstalledCatalog()
    {
        auto *previous = catalogReply_;
        catalogReply_ = nullptr;
        if (previous)
            previous->abort();
        const int request = ++localCatalogRequest_;
        more_->hide();
        entries_.clear();
        list_->clear();
        if (!installer_.available()) {
            statusBar()->showMessage(QStringLiteral("Installation helper unavailable."));
            return;
        }
        QMap<QString, QStringList> folders;
        const QString gameFilter = filterValue(game_);
        for (const QString &key : gameKeys()) {
            if (!gameFilter.isEmpty() && gameFilter != key)
                continue;
            const auto folder = ownGameFolder(key, false);
            if (!folder.isEmpty())
                folders[folder].append(key);
        }
        if (folders.isEmpty()) {
            statusBar()->showMessage(QStringLiteral("No game mods folders were found."));
            return;
        }

        statusBar()->showMessage(QStringLiteral("Loading installed mods…"));
        auto local = std::make_shared<LocalCatalog>();
        local->remaining = folders.size();
        for (auto folder = folders.cbegin(); folder != folders.cend(); ++folder) {
            const auto games = folder.value();
            installer_.run(folder.key(), {}, [this, games, local, request, folder = folder.key()](int code, const QJsonObject &result, const QString &error) {
                if (localCatalogRequest_ != request)
                    return;
                if (code != 0)
                    local->errors.append(error);
                for (const auto value : result.value(QStringLiteral("installed")).toArray()) {
                    const auto item = value.toObject();
                    const QString key = item.value(QStringLiteral("key")).toString();
                    CatalogEntry entry;
                    std::tie(entry.game, entry.slug) = splitInstallKey(key);
                    entry.name = entry.slug;
                    const auto current = item.value(QStringLiteral("current")).toObject();
                    entry.version = current.value(QStringLiteral("version")).toString();
                    entry.folder = current.value(QStringLiteral("folders")).toArray().first().toObject().value(QStringLiteral("id")).toString();
                    if (renamableSet(entry) && !entry.folder.isEmpty())
                        entry.name = entry.folder; // disc sets go by their folder: the name the player gave it
                    entry.target = gameInFolder(entry.game, games);
                    entry.converted = isConverted(folder, entry);
                    addUpdate(entry);
                    if (!entry.target.isEmpty())
                        local->mods.append(entry);
                }
                if (--local->remaining != 0)
                    return;
                entries_ = local->mods;
                // Mods with a newer version first.
                std::stable_partition(entries_.begin(), entries_.end(), [](const CatalogEntry &entry) { return !entry.update.isEmpty(); });
                for (const auto &entry : entries_) {
                    auto *row = new QListWidgetItem(entry.name + QStringLiteral("\n") + entry.version + QStringLiteral(" · ") +
                                   gameProfile(targetGame(entry)).label +
                                   (entry.update.isEmpty() ? QString() : QStringLiteral("\nUpdate available: %1").arg(entry.update)), list_);
                    if (!entry.update.isEmpty())
                        row->setForeground(QColor(QStringLiteral("#ffd479")));
                }
                if (!local->errors.isEmpty()) {
                    statusBar()->showMessage(local->errors.join(QStringLiteral("; ")));
                } else {
                    statusBar()->showMessage(entries_.isEmpty() ? QStringLiteral("No mods installed by GT Mod Manager.") : QString());
                }
                if (!entries_.isEmpty())
                    list_->setCurrentRow(0);
            });
        }
    }

    void loadCatalog(bool append = false)
    {
        if (installedOnly_) {
            loadInstalledCatalog();
            return;
        }
        ++localCatalogRequest_;
        auto *previous = catalogReply_;
        catalogReply_ = nullptr;
        if (previous)
            previous->abort();
        QUrl url = endpoint(QStringLiteral("/api/v1/mods"));
        QUrlQuery query;
        // GT4 SpecII Revisited plays GT4 Revisited's mods (the two share a mods folder); the site lists them as gt4r.
        const QString catalogGame = filterValue(game_);
        query.addQueryItem(QStringLiteral("game"), catalogGame == QStringLiteral("specii") ? QStringLiteral("gt4r") : catalogGame);
        query.addQueryItem(QStringLiteral("category"), catalogCategory_);
        if (!catalogCollection_.isEmpty())
            query.addQueryItem(QStringLiteral("collection"), catalogCollection_);
        if (!catalogMake_.isEmpty())
            query.addQueryItem(QStringLiteral("make"), catalogMake_);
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
                    (entry.game != QStringLiteral("gt3r") && entry.game != QStringLiteral("gt4r") && entry.game != QStringLiteral("tt-rspec"))) {
                    continue;
                }
                entries_.append(entry);
                const QString makeLabel = object.value(QStringLiteral("make_label")).toString().left(40);
                list_->addItem(entry.name + QStringLiteral("\n") + entry.version + QStringLiteral(" · ") +
                               catalogGameLabel(entry.game) + QStringLiteral(" · ") + entry.category +
                               (makeLabel.isEmpty() ? QString() : QStringLiteral(" · ") + makeLabel));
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
        const QString gameLabel = !entry ? QString() :
            entry->target.isEmpty() ? catalogGameLabel(entry->game) : gameProfile(entry->target).label;
        meta_->setText(entry && !entry->category.isEmpty() ?
            gameLabel + QStringLiteral(" · ") + entry->category : gameLabel);
        description_ = entry ? entry->description : QString();
        setVersions(entry ? QList<CatalogEntry>{*entry} : QList<CatalogEntry>());
        refreshInstalled();
        // (an installed mod's versions are the site's only when it has a newer one)
        if (!entry || (installedOnly_ && entry->update.isEmpty()))
            return;

        const auto base = *entry;
        detailsReply_ = get(detailsUrl(base));
        readResponse(detailsReply_, catalogLimit, [this, base](QNetworkReply *reply, const QByteArray &data) {
            if (detailsReply_ != reply)
                return;
            detailsReply_ = nullptr;
            if (reply->error() != QNetworkReply::NoError)
                return;
            const QJsonObject mod = QJsonDocument::fromJson(data).object();
            const QList<CatalogEntry> releases = releasesOf(base, mod);
            if (releases.isEmpty())
                return;
            description_ = mod.value(QStringLiteral("description")).toString();
            const QString contributor = mod.value(QStringLiteral("username")).toString();
            if (!contributor.isEmpty())
                meta_->setText(meta_->text() + QStringLiteral(" · Uploaded by ") + contributor);
            setVersions(releases);
        });
    }

    // Where the site has a mod: a converted one is GT4 Revisited's.
    QUrl detailsUrl(const CatalogEntry &entry) const
    {
        return endpoint(QStringLiteral("/api/v1/mods/") + (entry.converted ? QStringLiteral("gt4r") : entry.game) + u'/' + entry.slug);
    }

    static QList<CatalogEntry> releasesOf(const CatalogEntry &base, const QJsonObject &mod)
    {
        QList<CatalogEntry> releases;
        for (const auto &value : mod.value(QStringLiteral("versions")).toArray()) {
            auto release = base;
            setRelease(release, value.toObject());
            if (release.id > 0 && validVersion(release.version))
                releases.append(release);
        }
        return releases;
    }

    // Whether an installed GT3 Revisited mod was converted from GT4 Revisited's: by the converter's report in its folder,
    // else because the site has a mod of that name for GT4 Revisited only.
    bool isConverted(const QString &folder, const CatalogEntry &entry) const
    {
        if (entry.game != QStringLiteral("gt3r"))
            return false;
        if (!phone && QFileInfo(QDir(folder).filePath(entry.folder + QStringLiteral("/car-conversion-log.txt"))).isFile())
            return true;
        return !latest_.contains(QStringLiteral("gt3r-") + entry.slug) && latest_.contains(QStringLiteral("gt4r-") + entry.slug);
    }

    // The site's name for an installed mod, and its newest version when that is newer.
    void addUpdate(CatalogEntry &entry) const
    {
        const auto latest = latest_.constFind((entry.converted ? QStringLiteral("gt4r") : entry.game) + u'-' + entry.slug);
        if (latest == latest_.cend())
            return;
        entry.name = latest->name;
        if (newerVersion(latest->version, entry.version))
            entry.update = latest->version;
    }

    // Asks the site for every mod's newest version, then compares the installed ones.
    void checkUpdates()
    {
        auto *previous = latestReply_;
        latestReply_ = nullptr;
        if (previous)
            previous->abort();
        latestReply_ = get(endpoint(QStringLiteral("/api/v1/mods/latest")));
        readResponse(latestReply_, catalogLimit, [this](QNetworkReply *reply, const QByteArray &data) {
            if (latestReply_ != reply)
                return;
            latestReply_ = nullptr;
            if (reply->error() != QNetworkReply::NoError)
                return; // offline, or a site from before it could tell: what is known stays
            const auto latest = parseLatestMods(data);
            if (latest.isEmpty())
                return;
            latest_ = latest;
            findUpdates();
            if (installedOnly_ && !installerBusy_ && !downloadReply_)
                loadInstalledCatalog();
        });
    }

    // Reads what is installed in every game's mods folder and shows how much of it has a newer version.
    void findUpdates()
    {
        const int request = ++updatesRequest_;
        if (latest_.isEmpty() || !installer_.available())
            return;
        QMap<QString, QStringList> folders;
        for (const QString &key : gameKeys())
            if (const QString folder = ownGameFolder(key, false); !folder.isEmpty())
                folders[folder].append(key);
        if (folders.isEmpty()) {
            showUpdates({});
            return;
        }
        auto found = std::make_shared<QList<CatalogEntry>>();
        auto remaining = std::make_shared<qsizetype>(folders.size());
        for (auto folder = folders.cbegin(); folder != folders.cend(); ++folder) {
            installer_.run(folder.key(), {}, [this, request, found, remaining, folder = folder.key(), games = folder.value()](int code, const QJsonObject &result, const QString &) {
                if (request != updatesRequest_)
                    return;
                for (const auto value : code == 0 ? result.value(QStringLiteral("installed")).toArray() : QJsonArray()) {
                    const auto item = value.toObject(), current = item.value(QStringLiteral("current")).toObject();
                    CatalogEntry entry;
                    std::tie(entry.game, entry.slug) = splitInstallKey(item.value(QStringLiteral("key")).toString());
                    entry.version = current.value(QStringLiteral("version")).toString();
                    entry.folder = current.value(QStringLiteral("folders")).toArray().first().toObject().value(QStringLiteral("id")).toString();
                    entry.target = gameInFolder(entry.game, games);
                    entry.converted = isConverted(folder, entry);
                    addUpdate(entry);
                    if (!entry.update.isEmpty() && !entry.target.isEmpty())
                        found->append(entry);
                }
                if (--*remaining == 0)
                    showUpdates(*found);
            });
        }
    }

    void showUpdates(const QList<CatalogEntry> &updates)
    {
        updates_ = updates;
        const qsizetype count = updates_.size();
        installedTab_->setText(count ? QStringLiteral("Installed (%1)").arg(count) : QStringLiteral("Installed"));
        installedTab_->setToolTip(count ? QStringLiteral("Mods installed by GT Mod Manager; %1 with a newer version").arg(count) :
                                          QStringLiteral("Mods installed by GT Mod Manager"));
        QStringList names;
        for (const auto &entry : updates_)
            if (names.size() < 3)
                names.append(entry.name.left(40) + u' ' + entry.update);
        if (count > names.size())
            names.append(QStringLiteral("%1 more").arg(count - names.size()));
        updateNotice_->setText(phone ? QStringLiteral("%1 installed %2").arg(count).arg(count == 1 ? QStringLiteral("mod has an update") : QStringLiteral("mods have updates")) :
            (count == 1 ? QStringLiteral("An installed mod has an update: ") : QStringLiteral("%1 installed mods have updates: ").arg(count)) + names.join(QStringLiteral(", ")));
        updateNotice_->setToolTip(QStringLiteral("Show the installed mods"));
        showUpdateActions();
    }

    void showUpdateActions()
    {
        updateNotice_->setVisible(!updates_.isEmpty() && !installedOnly_);
        updateAll_->setVisible(!updates_.isEmpty() && installedOnly_);
        updateAll_->setText(QStringLiteral("Update all (%1)").arg(updates_.size()));
        updateAll_->setEnabled(!updates_.isEmpty() && !downloadReply_ && !installerBusy_ && !updating_);
    }

    void updateAllMods()
    {
        if (updates_.isEmpty() || installerBusy_ || downloadReply_ || updating_)
            return;
        QStringList names;
        for (const auto &entry : updates_)
            names.append(QStringLiteral("%1 %2 → %3 (%4)").arg(entry.name, entry.version, entry.update, gameProfile(targetGame(entry)).label));
        const qsizetype rest = names.size() - 12;
        if (rest > 1)
            names = names.mid(0, 12) << QStringLiteral("and %1 more").arg(rest);
        if (!confirmModChange(QStringLiteral("Update all"),
            QStringLiteral("Install the newest version of these mods?\n\n%1\n\nEach keeps its present version for Roll back. "
                           "Close the games before changing mods.").arg(names.join(u'\n'))))
            return;
        updating_ = true;
        updateNext(std::make_shared<QList<CatalogEntry>>(updates_), 0, std::make_shared<QStringList>());
    }

    // Updates the first of `waiting`, then the rest. One that fails is named at the end and does not stop the others.
    void updateNext(std::shared_ptr<QList<CatalogEntry>> waiting, int updated, std::shared_ptr<QStringList> failed)
    {
        if (waiting->isEmpty()) {
            updating_ = false;
            updateDownloadActions();
            const QString text = updated == 1 ? QStringLiteral("1 mod updated.") : QStringLiteral("%1 mods updated.").arg(updated);
            statusBar()->showMessage(failed->isEmpty() ? text : text + QStringLiteral(" Not updated: ") + failed->join(QStringLiteral(", ")));
            return;
        }
        const CatalogEntry entry = waiting->takeFirst();
        const auto next = [this, waiting, updated, failed, name = entry.name](bool good) {
            if (!good)
                failed->append(name);
            // (after the operation that ended has put its state away)
            QTimer::singleShot(0, this, [this, waiting, updated, failed, good] { updateNext(waiting, updated + good, failed); });
        };
        statusBar()->showMessage(QStringLiteral("Updating %1…").arg(entry.name));
        updateDownloadActions();
        readResponse(get(detailsUrl(entry)), catalogLimit, [this, entry, next](QNetworkReply *reply, const QByteArray &data) {
            const auto releases = reply->error() == QNetworkReply::NoError ? releasesOf(entry, QJsonDocument::fromJson(data).object()) : QList<CatalogEntry>();
            const auto release = std::find_if(releases.cbegin(), releases.cend(), [&entry](const CatalogEntry &r) { return r.version == entry.update; });
            if (release == releases.cend() || !release->canDownload()) {
                next(false);
                return;
            }
            InstallRequest request{ownGameFolder(targetGame(entry), false), QStringLiteral("install"), *release, std::make_shared<QTemporaryDir>()};
            request.done = next;
            if (release->converted) {
                request.carPort = installer_.carPortProgram();
                request.disc = request.carPort.isEmpty() ? QString() : discImage(QStringLiteral("gt3r"), QStringLiteral("carport/gt3disc"),
                    QStringLiteral("Choose your Gran Turismo 3 disc image"));
            }
            if (request.folder.isEmpty() || !request.archive->isValid() || (release->converted && request.disc.isEmpty()) ||
                (converts(*release) && !selectConversionInputs(request))) {
                next(false);
                return;
            }
            download(request);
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
            if (release->pcsx2)
                text.append(release->includesDumps ? QStringLiteral("PCSX2 texture pack. Converts locally with your game disc. Includes dumps.") :
                    QStringLiteral("PCSX2 texture pack. Converts locally with your game disc and matching PCSX2 dumps when needed."));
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
        stopPicture();
        loadedPictures_.clear();
        screenshot_->clear();
        screenshot_->hide();
        pictures_->hide();
        pictureCount_->hide();
        pictureRelease_ = release ? release->id : 0;
        pictureTotal_ = release ? release->pictures : 0;
        if (pictureTotal_ > 0)
            showPicture(0);
    }

    void stopPicture()
    {
        auto *previous = screenshotReply_;
        screenshotReply_ = nullptr;
        if (previous)
            previous->abort();
    }

    // The previous picture stays until the next one is here.
    void showPicture(int index)
    {
        if (pictureTotal_ < 1)
            return;
        stopPicture();
        picture_ = (index + pictureTotal_) % pictureTotal_;
        const bool several = pictureTotal_ > 1;
        previousPicture_->setVisible(several);
        nextPicture_->setVisible(several);
        pictureCount_->setVisible(several);
        pictureCount_->setText(QStringLiteral("%1 / %2").arg(picture_ + 1).arg(pictureTotal_));
        if (several)
            pictures_->show();
        if (loadedPictures_.contains(picture_)) {
            setPicture(loadedPictures_.value(picture_));
            return;
        }
        QUrl url = endpoint(QStringLiteral("/api/v1/versions/%1/screenshot").arg(pictureRelease_));
        if (picture_ > 0)
            url.setQuery(QStringLiteral("picture=%1").arg(picture_ + 1));
        screenshotReply_ = get(url);
        readResponse(screenshotReply_, 4 * 1024 * 1024, [this](QNetworkReply *reply, const QByteArray &data) {
            if (screenshotReply_ != reply)
                return;
            screenshotReply_ = nullptr;
            QPixmap pixmap;
            if (reply->error() == QNetworkReply::NoError) {
                QBuffer buffer;
                buffer.setData(data);
                buffer.open(QIODevice::ReadOnly);
                QImageReader image(&buffer, "jpeg");
                const QSize size = image.size();
                if (size.isValid() && size.width() <= 4096 && size.height() <= 4096) {
                    const int buttons = pictureTotal_ > 1 ? 2 * (pictureButtonWidth + pictures_->layout()->spacing()) : 0;
                    image.setScaledSize(size.scaled(qMax(150, details_->width() - buttons), 160, Qt::KeepAspectRatio));
                    pixmap = QPixmap::fromImage(image.read());
                }
            }
            if (!pixmap.isNull())
                loadedPictures_.insert(picture_, pixmap);
            setPicture(pixmap);
        });
    }

    void setPicture(const QPixmap &pixmap)
    {
        if (pixmap.isNull()) {
            // The counter must not name a picture that is not the one shown.
            screenshot_->setText(pictureTotal_ > 1 ? QStringLiteral("This picture could not be loaded.") : QString());
            screenshot_->setVisible(pictureTotal_ > 1);
            return;
        }
        screenshot_->setPixmap(pixmap);
        screenshot_->show();
        pictures_->show();
    }

    // A set the app converted from a disc (gt4-disc-cars-<serial>, gt4-disc-courses-<serial>), or one the player renamed
    // (…-group-<name>): its folder can take a name of the player's.
    static bool renamableSet(const CatalogEntry &entry)
    {
        static const QRegularExpression set(QStringLiteral("^gt[34]-disc-(cars|courses)(-[a-z0-9]{1,20}|-group-[a-z0-9-]+)?$"));
        return set.match(entry.slug).hasMatch();
    }

    void renameSet()
    {
        const auto *chosen = selection();
        if (!chosen || !renamableSet(*chosen) || installerBusy_)
            return;
        const CatalogEntry entry = *chosen;
        const GameProfile &profile = gameProfile(targetGame(entry));
        const QString folder = entryFolder(entry, false);
        if (folder.isEmpty())
            return;
        QInputDialog ask(this);
        ask.setWindowTitle(QStringLiteral("Rename folder"));
        ask.setLabelText(QStringLiteral("New name for %1 in the %2 mods folder.\n\nUse letters, numbers, dots, dashes and underscores (spaces "
                                        "become underscores). The set stays installed as its own group, and the next import from this "
                                        "disc starts a new folder.").arg(entry.folder, profile.label));
        ask.setTextValue(entry.folder);
        // The explanation wraps, so the dialog fits a phone screen and its OK button stays in view.
        for (auto *text : ask.findChildren<QLabel *>())
            text->setWordWrap(true);
        ask.setMaximumWidth(phone ? width() - 32 : 640);
        if (phone)
            ask.setMinimumWidth(width() - 32);
        if (ask.exec() != QDialog::Accepted)
            return;
        QString name = ask.textValue().trimmed();
        if (name.isEmpty() || name == entry.folder)
            return;
        name.replace(QRegularExpression(QStringLiteral("\\s+")), QStringLiteral("_"));
        static const QRegularExpression valid(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$"));
        static const QRegularExpression reserved(QStringLiteral("^(gt3_disc_cars|gt4_disc_cars|gt4_disc_courses)(_|$)"),
            QRegularExpression::CaseInsensitiveOption);
        QString problem;
        if (!valid.match(name).hasMatch())
            problem = QStringLiteral("Use letters, numbers, dots, dashes and underscores, starting with a letter or number (96 at most).");
        else if (reserved.match(name).hasMatch())
            problem = QStringLiteral("Names starting with gt3_disc_cars, gt4_disc_cars or gt4_disc_courses are kept for new imports.");
        if (!problem.isEmpty()) {
            QMessageBox warning(QMessageBox::Warning, QStringLiteral("Rename folder"), problem, QMessageBox::Ok, this);
            warning.setTextFormat(Qt::PlainText);
            warning.exec();
            return;
        }
        if (profile.running()) {
            QMessageBox warning(QMessageBox::Warning, QStringLiteral("%1 is running").arg(profile.label),
                QStringLiteral("Close %1 before renaming its mod folders.").arg(profile.label), QMessageBox::Ok, this);
            warning.setTextFormat(Qt::PlainText);
            warning.exec();
            return;
        }
        installerBusy_ = true;
        ++installationRequest_;
        updateDownloadActions();
        statusBar()->showMessage(QStringLiteral("Renaming %1…").arg(entry.folder));
        installer_.run(folder, {QStringLiteral("-operation"), QStringLiteral("rename"), QStringLiteral("-key"), installKey(entry),
                                QStringLiteral("-name"), name},
            [this, entry, name](int code, const QJsonObject &, const QString &error) {
                installerBusy_ = false;
                if (code != 0) {
                    QMessageBox warning(QMessageBox::Warning, QStringLiteral("Rename failed"), error, QMessageBox::Ok, this);
                    warning.setTextFormat(Qt::PlainText);
                    warning.exec();
                    statusBar()->showMessage(error);
                    refreshInstalled();
                    return;
                }
                statusBar()->showMessage(QStringLiteral("%1 renamed to %2.").arg(entry.folder, name));
                loadCatalog();
            });
    }

    QString installKey(const CatalogEntry &entry) const
    {
        return entry.game + u'-' + entry.slug;
    }

    void updateDownloadActions()
    {
        const auto *release = selectedRelease();
        const bool busy = downloadReply_ || installerBusy_ || updating_;
        showUpdateActions();
        fetch_->setEnabled(release && release->canDownload() && !busy);
        fetch_->setToolTip(release && !release->canDownload() ?
            QStringLiteral("Archive size and checksum are unavailable from this repository.") : QString());
        cancel_->setVisible(downloadReply_ != nullptr);
        const bool installed = !installedVersions_.isEmpty();
        // Installed for every game it can go to (a GT4 Revisited mod can go to two): nothing left to install.
        const bool everywhere = release && installed && std::all_of(installedGames_.cbegin(), installedGames_.cend(),
            [this, release](const QString &game) { return installedVersions_.value(game) == release->version; });
        install_->setText(installed ? QStringLiteral("Install this version") : QStringLiteral("Install version"));
        if (everywhere)
            install_->setText(QStringLiteral("Installed"));
        // (which game is still to be asked, when the mod can go to two)
        const bool converting = release && release->pcsx2 && std::any_of(installedGames_.cbegin(), installedGames_.cend(),
            [release](const QString &game) { auto entry = *release; entry.target = game; return converts(entry); });
        if (converting && !everywhere)
            install_->setText(QStringLiteral("Convert and install"));
        if (release && !release->update.isEmpty() && release->version == release->update && !everywhere)
            install_->setText(QStringLiteral("Update to %1").arg(release->update));
        // A PCSX2 texture pack is converted by the bundled converter (or the game's gt3tool / gt4tool on a computer).
        const bool noConverter = ((release && release->converted) || (converting && phone)) && installer_.carPortProgram().isEmpty();
        install_->setEnabled(release && release->canDownload() && installer_.available() && !noConverter &&
            !busy && !checkingInstalled_ && !everywhere);
        rollback_->setEnabled(installed && !previousVersions_.isEmpty() && !busy && !checkingInstalled_);
        uninstall_->setEnabled(installed && !busy && !checkingInstalled_);
        const auto *chosen = selection();
        rename_->setVisible(installedOnly_ && chosen && renamableSet(*chosen));
        rename_->setEnabled(installed && !busy && !checkingInstalled_);
        const bool gt4Cars = release && release->game == QStringLiteral("gt4r") && release->category == QStringLiteral("cars") &&
            !release->pcsx2; // a PCSX2 texture pack is no car to convert
        installGt3_->setVisible(gt4Cars && !installedOnly_);
        installGt3_->setEnabled(gt4Cars && release->canDownload() && installer_.available() &&
            !installer_.carPortProgram().isEmpty() && !busy);
        if (gt4Cars && !gt3InstalledVersion_.isEmpty())
            installGt3_->setText(QStringLiteral("Reinstall for GT3 Revisited"));
        else
            installGt3_->setText(QStringLiteral("Install for GT3 Revisited"));
        uninstallGt3_->setVisible(gt4Cars && !gt3InstalledVersion_.isEmpty());
        uninstallGt3_->setEnabled(installer_.available() && !busy);
        installGt3_->setToolTip(gt4Cars && installer_.carPortProgram().isEmpty() ?
            QStringLiteral("The gtcarport converter is missing from this GT Mod Manager installation.") :
            QStringLiteral("Converts these GT4 Revisited cars into a GT3 Revisited car mod with your Gran Turismo 3 disc."));
    }

    void refreshInstalled()
    {
        const auto request = ++installationRequest_;
        checkingInstalled_ = false;
        installedGames_.clear();
        installedVersions_.clear();
        previousVersions_.clear();
        installedStatus_->clear();
        updateDownloadActions();
        if (installerBusy_)
            return;
        const auto *entry = selection();
        if (!entry)
            return;
        if (!installer_.available()) {
            installedStatus_->setText(QStringLiteral("Installation helper unavailable."));
            return;
        }
        installedGames_ = entry->target.isEmpty() ? installGames(entry->game) : QStringList{entry->target};
        updateDownloadActions();
        QMap<QString, QString> folders; // by game
        for (const QString &game : installedGames_)
            if (const QString folder = ownGameFolder(game, false); !folder.isEmpty())
                folders.insert(game, folder);
        if (folders.isEmpty()) {
            installedStatus_->setText(QStringLiteral("Choose a game mods folder when installing."));
            return;
        }
        refreshGt3Installed(*entry);
        const auto key = installKey(*entry);
        checkingInstalled_ = true;
        installedStatus_->setText(QStringLiteral("Checking installed versions…"));
        updateDownloadActions();
        auto remaining = std::make_shared<int>(int(folders.size()));
        auto errors = std::make_shared<QStringList>();
        for (auto folder = folders.cbegin(); folder != folders.cend(); ++folder) {
            installer_.run(folder.value(), {}, [this, request, key, remaining, errors, game = folder.key()](int code, const QJsonObject &result, const QString &error) {
                if (request != installationRequest_)
                    return;
                if (code != 0)
                    errors->append(error);
                for (const auto value : result.value(QStringLiteral("installed")).toArray()) {
                    const auto item = value.toObject();
                    if (code != 0 || item.value(QStringLiteral("key")).toString() != key)
                        continue;
                    const auto version = [&item](const QString &which) {
                        return item.value(which).toObject().value(QStringLiteral("version")).toString();
                    };
                    if (const QString current = version(QStringLiteral("current")); !current.isEmpty())
                        installedVersions_.insert(game, current);
                    if (const QString previous = version(QStringLiteral("previous")); !previous.isEmpty())
                        previousVersions_.insert(game, previous);
                    break;
                }
                if (--*remaining != 0)
                    return;
                checkingInstalled_ = false;
                installedStatus_->setText(errors->isEmpty() ? installedText() : errors->join(QStringLiteral("; ")));
                updateDownloadActions();
            });
        }
    }

    // What refreshInstalled found, for each game when the mod can go to more than one.
    QString installedText() const
    {
        QStringList parts;
        if (installedVersions_.isEmpty())
            parts.append(QStringLiteral("Not installed by GT Mod Manager"));
        for (const QString &game : installedGames_) {
            const QString version = installedVersions_.value(game);
            if (version.isEmpty())
                continue;
            parts.append(installedGames_.size() > 1 ? QStringLiteral("%1: %2 installed").arg(gameProfile(game).label, version) :
                                                      QStringLiteral("Installed version: %1").arg(version));
            if (const QString previous = previousVersions_.value(game); !previous.isEmpty())
                parts.append(QStringLiteral("Rollback available: %1").arg(previous));
        }
        if (!gt3InstalledVersion_.isEmpty())
            parts.append(QStringLiteral("GT3 Revisited: %1 installed").arg(gt3InstalledVersion_));
        return parts.join(QStringLiteral(" · "));
    }

    // The games a site mod can be installed for. GT4 Revisited's mods play in GT4 SpecII Revisited too: both, when each has
    // a mods folder of its own (always on Android, where only the installed games count; on a computer they share one
    // unless the player chose another folder for either).
    QStringList installGames(const QString &game)
    {
        const QString specii = QStringLiteral("specii");
        if (game != QStringLiteral("gt4r"))
            return {game};
#ifdef Q_OS_ANDROID
        if (!androidInstalled(specii))
            return {game};
        return androidInstalled(game) ? QStringList{game, specii} : QStringList{specii};
#else
        if (ownGameFolder(specii, false).isEmpty())
            return {game};
        return gt4FolderShared() ? QStringList{sharedGt4Game()} : QStringList{game, specii};
#endif
    }

    // Which of `games`, whose mods folder it is, an installed mod of `game` counts for; empty: none.
    QString gameInFolder(const QString &game, const QStringList &games)
    {
        const QString specii = QStringLiteral("specii");
        if (game == QStringLiteral("gt4r") && games.contains(game) && games.contains(specii))
            return sharedGt4Game();
        return games.contains(game) ? game : game == QStringLiteral("gt4r") && games.contains(specii) ? specii : QString();
    }

    // Whether GT4 Revisited and GT4 SpecII Revisited have one mods folder, as they do unless the player chose another for
    // either (never on Android).
    bool gt4FolderShared()
    {
        const QString own = ownGameFolder(QStringLiteral("gt4r"), false), other = ownGameFolder(QStringLiteral("specii"), false);
        return !phone && !own.isEmpty() && QFileInfo(own).canonicalFilePath() == QFileInfo(other).canonicalFilePath();
    }

    // Which of the two plays the mods of the folder they share: SpecII reads more in a mod than GT4 Revisited, so mods are
    // installed and checked by the rules of the one the player has. The player's own answer (More, or when asked), else
    // the only one that is installed, else GT4 Revisited. known: whether that is more than a guess.
    QString sharedGt4Game(bool *known = nullptr) const
    {
        const QString gt4r = QStringLiteral("gt4r"), specii = QStringLiteral("specii");
        const QString chosen = QSettings().value(QStringLiteral("games/sharedGt4")).toString();
        const bool answered = chosen == gt4r || chosen == specii;
        const bool first = !answered && !QStandardPaths::findExecutable(gameProfile(gt4r).executable).isEmpty();
        const bool second = !answered && !QStandardPaths::findExecutable(gameProfile(specii).executable).isEmpty();
        if (known)
            *known = answered || first != second;
        return answered ? chosen : second && !first ? specii : gt4r;
    }

    // Asks once which GT4 game plays the shared folder's mods, when that is not known. False: canceled.
    bool settleSharedGt4()
    {
        bool known = false;
        sharedGt4Game(&known);
        if (known || !gt4FolderShared())
            return true;
        const QString chosen = chooseGame(QStringLiteral("Which GT4 game do you play?"),
            QStringLiteral("GT4-Revisited and GT4 SpecII Revisited share one mods folder, and SpecII can use more in a mod. Which one "
                           "should the app install and check mods for? If you play both, choose SpecII. You can change this under More."),
            {QStringLiteral("gt4r"), QStringLiteral("specii")});
        if (chosen.isEmpty())
            return false;
        QSettings().setValue(QStringLiteral("games/sharedGt4"), chosen);
        refreshInstalled();
        return true;
    }

    // Whether installing it converts a PCSX2 texture pack: GT4 SpecII Revisited and Tourist Trophy: R-Spec read one as it is.
    static bool converts(const CatalogEntry &entry)
    {
        const QString game = targetGame(entry);
        return entry.pcsx2 && game != QStringLiteral("specii") && game != QStringLiteral("tt-rspec");
    }

    QString entryFolder(const CatalogEntry &entry, bool choose)
    {
        return entry.target.isEmpty() ? gameFolder(entry.game, choose) : ownGameFolder(entry.target, choose);
    }

    // The player picks one of `games`; those in `off` are shown but cannot be picked. Empty: canceled.
    QString chooseGame(const QString &title, const QString &question, const QStringList &games, const QStringList &off = {})
    {
        if (games.size() == 1)
            return games.first();
        QDialog dialog(this);
        dialog.setObjectName(QStringLiteral("gameChoice"));
        dialog.setWindowTitle(title);
        auto *layout = new QVBoxLayout(&dialog);
        auto *text = new QLabel(question, &dialog);
        text->setTextFormat(Qt::PlainText);
        text->setWordWrap(true);
        layout->addWidget(text);
        QString chosen;
        const QString filter = filterValue(game_);
        for (const QString &game : games) {
            const bool taken = off.contains(game);
            auto *button = new QPushButton(gameProfile(game).label + (taken ? QStringLiteral(" (installed)") : QString()), &dialog);
            button->setObjectName(QStringLiteral("choose-") + game);
            button->setEnabled(!taken);
            button->setAutoDefault(false);
            if (!phone)
                button->setToolTip(QDir::toNativeSeparators(ownGameFolder(game, false)));
            connect(button, &QPushButton::clicked, &dialog, [&dialog, &chosen, game] { chosen = game; dialog.accept(); });
            layout->addWidget(button);
            if (!taken && game == filter) // the game the catalog is showing
                button->setDefault(true);
        }
        auto *cancel = new QPushButton(QStringLiteral("Cancel"), &dialog);
        cancel->setAutoDefault(false);
        connect(cancel, &QPushButton::clicked, &dialog, &QDialog::reject);
        layout->addWidget(cancel);
        dialog.setMinimumWidth(phone ? width() - 32 : 380);
        return dialog.exec() == QDialog::Accepted ? chosen : QString();
    }

    // A GT4 Revisited car mod may also be installed into GT3 Revisited, converted (key gt3r-<slug>).
    void refreshGt3Installed(const CatalogEntry &entry)
    {
        const auto request = ++gt3Request_;
        gt3InstalledVersion_.clear();
        if (entry.game != QStringLiteral("gt4r") || entry.category != QStringLiteral("cars") || entry.pcsx2)
            return;
        const QString folder = gameFolder(QStringLiteral("gt3r"), false);
        if (folder.isEmpty())
            return;
        const QString key = QStringLiteral("gt3r-") + entry.slug;
        installer_.run(folder, {}, [this, request, key](int code, const QJsonObject &result, const QString &) {
            if (request != gt3Request_ || code != 0)
                return;
            for (const auto value : result.value(QStringLiteral("installed")).toArray()) {
                const auto item = value.toObject();
                if (item.value(QStringLiteral("key")).toString() == key)
                    gt3InstalledVersion_ = item.value(QStringLiteral("current")).toObject().value(QStringLiteral("version")).toString();
            }
            if (!gt3InstalledVersion_.isEmpty() && !installedStatus_->text().contains(QStringLiteral("GT3 Revisited")))
                installedStatus_->setText(installedStatus_->text() +
                    QStringLiteral(" · GT3 Revisited: %1 installed").arg(gt3InstalledVersion_));
            updateDownloadActions();
        });
    }

    void uninstallCarsFromGt3()
    {
        const auto *selected = selection();
        if (!selected || gt3InstalledVersion_.isEmpty() || installerBusy_ || downloadReply_)
            return;
        auto entry = *selected;
        const QString folder = gameFolder(QStringLiteral("gt3r"), false);
        if (folder.isEmpty())
            return;
        if (!confirmModChange(QStringLiteral("Uninstall from GT3 Revisited"),
            QStringLiteral("Uninstall the GT3 Revisited conversion of %1 and its saved rollback version? "
                           "Close the game before changing mods.").arg(entry.name)))
            return;
        entry.game = QStringLiteral("gt3r");
        entry.target.clear();
        runInstallOperation(InstallRequest{folder, QStringLiteral("uninstall"), entry, {}});
    }

    bool confirmModChange(const QString &title, const QString &message)
    {
        QMessageBox prompt(QMessageBox::Question, title, message, QMessageBox::Yes | QMessageBox::No, this);
        prompt.setTextFormat(Qt::PlainText);
        prompt.setTextInteractionFlags(Qt::NoTextInteraction);
        prompt.setDefaultButton(QMessageBox::No);
        return prompt.exec() == QMessageBox::Yes;
    }

    // A disc image as the player knows it: its file name on Android (a content URI), else its path.
    QString discName(const QString &disc) const
    {
#ifdef Q_OS_ANDROID
        if (disc.startsWith(QStringLiteral("content://")))
            return QJniObject::callStaticMethod<jstring>("org/gtmods/manager/GameFolders", "discName",
                "(Landroid/content/Context;Ljava/lang/String;)Ljava/lang/String;", androidContext().object(),
                QJniObject::fromString(disc).object<jstring>()).toString();
#endif
        return QDir::toNativeSeparators(disc);
    }

    // The disc a game plays, as the player knows it.
    static QString discTitle(const QString &game)
    {
        return game == QStringLiteral("gt3r") ? QStringLiteral("Gran Turismo 3") :
               game == QStringLiteral("specii") ? QStringLiteral("Gran Turismo 4 Online Public Beta") : QStringLiteral("Gran Turismo 4");
    }

    // The settings that keep a game's disc image: the PCSX2 converter's and the car converter's.
    static QStringList discSettings(const QString &game)
    {
        if (game == QStringLiteral("specii"))
            return {QStringLiteral("carport/speciidisc")};
        return game == QStringLiteral("gt3r") ?
            QStringList{QStringLiteral("pcsx2/gt3r/disc"), QStringLiteral("carport/gt3disc")} :
            QStringList{QStringLiteral("pcsx2/gt4r/disc"), QStringLiteral("carport/gt4disc")};
    }

    // A game's disc image: the one chosen before while it is still there, else the one the game itself last opened (its
    // config.ini beside the mods folder, [game] disc), else the player chooses one. The choice is kept under `setting`.
    // With "Ask for the disc every time" on, the player always chooses (starting where the last one was), so discs of
    // different regions can take turns; a disc that was rejected is never taken again without the player choosing it.
    QString discImage(const QString &game, const QString &setting, const QString &title)
    {
        QSettings settings;
        const QString saved = settings.value(setting).toString();
        const QStringList rejected = settings.value(QStringLiteral("discs/rejected")).toStringList();
        const bool ask = settings.value(QStringLiteral("discs/askEveryTime"), false).toBool();
#ifdef Q_OS_ANDROID
        // A content URI the player picked once, readable for good (GameFolders.keepDisc).
        Q_UNUSED(game);
        Q_UNUSED(rejected);
        if (!ask && !saved.isEmpty() && QJniObject::callStaticMethod<jboolean>("org/gtmods/manager/GameFolders", "discUsable",
                "(Landroid/content/Context;Ljava/lang/String;)Z", androidContext().object(),
                QJniObject::fromString(saved).object<jstring>()))
            return saved;
#else
        if (!ask && !saved.isEmpty() && QFileInfo(saved).isFile())
            return saved;
        // (GT4 SpecII Revisited's config.ini is GT4 Revisited's too: its disc could be either game's.)
        const QString mods = ask || game == QStringLiteral("specii") ? QString() : gameFolder(game, false);
        if (!mods.isEmpty()) {
            const QSettings config(QDir(mods).absoluteFilePath(QStringLiteral("../config.ini")), QSettings::IniFormat);
            const QString used = config.value(QStringLiteral("game/disc")).toString();
            if (!used.isEmpty() && QFileInfo(used).isFile() && !rejected.contains(used)) {
                settings.setValue(setting, used);
                return used;
            }
        }
#endif
        return chooseDisc(game, title, saved);
    }

    // The player chooses `game`'s disc image; kept for every converter that uses that game's disc. Empty: canceled.
    QString chooseDisc(const QString &game, const QString &title, QString near = QString())
    {
        QSettings settings;
        for (const QString &key : discSettings(game))
            if (near.isEmpty())
                near = settings.value(key).toString();
#ifdef Q_OS_ANDROID
        Q_UNUSED(near);
        QMessageBox::information(this, QStringLiteral("Disc image"), title + QStringLiteral(" (.iso or .chd)."));
        QEventLoop wait;
        QString chosen;
        QtAndroidPrivate::startActivity(QJniObject::callStaticMethod<jobject>("org/gtmods/manager/GameFolders",
            "discIntent", "()Landroid/content/Intent;"), 2, [&](int, int resultCode, const QJniObject &data) {
            if (resultCode == -1 /* RESULT_OK */)
                chosen = QJniObject::callStaticMethod<jstring>("org/gtmods/manager/GameFolders", "keepDisc",
                    "(Landroid/content/Context;Landroid/content/Intent;)Ljava/lang/String;", androidContext().object(),
                    data.object()).toString();
            QMetaObject::invokeMethod(&wait, &QEventLoop::quit, Qt::QueuedConnection);
        });
        wait.exec();
#else
        const QString start = near.isEmpty() ? QString() : QFileInfo(near).absolutePath();
        const QString chosen = QFileDialog::getOpenFileName(this, title, start, QStringLiteral("Game disc images (*.iso *.chd)"));
#endif
        if (chosen.isEmpty())
            return chosen;
        for (const QString &key : discSettings(game))
            settings.setValue(key, chosen);
        QStringList rejected = settings.value(QStringLiteral("discs/rejected")).toStringList();
        rejected.removeAll(chosen);
        settings.setValue(QStringLiteral("discs/rejected"), rejected);
        return chosen;
    }

    // A disc image a converter rejected (or an operation with it failed): forgotten, so the next attempt asks for one.
    void forgetDisc(const QString &disc)
    {
        if (disc.isEmpty())
            return;
        QSettings settings;
        for (const QString &game : discGameKeys())
            for (const QString &key : discSettings(game))
                if (settings.value(key).toString() == disc)
                    settings.remove(key);
        QStringList rejected = settings.value(QStringLiteral("discs/rejected")).toStringList();
        if (!rejected.contains(disc))
            rejected.append(disc);
        settings.setValue(QStringLiteral("discs/rejected"), rejected);
    }

    bool selectConversionInputs(InstallRequest &request)
    {
        const QString game = request.entry.game;
        const QString tool = game == QStringLiteral("gt3r") ? QStringLiteral("gt3tool") : QStringLiteral("gt4tool");
        QSettings settings;
        const QString prefix = QStringLiteral("pcsx2/") + game + u'/';
        // The converter GT Mod Manager bundles converts packs as gt3tool and gt4tool do (on Android, where the app runs
        // no programs, it is the only one); the game's own tool when it is missing.
        const bool bundled = !installer_.carPortProgram().isEmpty();
        request.converter = bundled ? installer_.carPortProgram() : settings.value(prefix + QStringLiteral("tool")).toString();
        if (!bundled && !QFileInfo(request.converter).isExecutable())
            request.converter = QStandardPaths::findExecutable(tool);
        if (!bundled && !QFileInfo(request.converter).isExecutable()) {
            request.converter = QFileDialog::getOpenFileName(this,
                QStringLiteral("Choose %1 from your Revisited installation").arg(tool));
        }
        if (request.converter.isEmpty())
            return false;
        if (!bundled && QFileInfo(request.converter).completeBaseName().compare(tool, Qt::CaseInsensitive) != 0) {
            statusBar()->showMessage(QStringLiteral("Choose %1 from your Revisited installation.").arg(tool));
            settings.remove(prefix + QStringLiteral("tool"));
            return false;
        }
        request.disc = discImage(game, prefix + QStringLiteral("disc"), QStringLiteral("Choose the matching game disc image"));
        if (request.disc.isEmpty())
            return false;
        // (Dumps are a local folder the installer copies; a phone's folders are documents it cannot read so.)
        if (!request.entry.includesDumps && !phone) {
            if (confirmModChange(QStringLiteral("PCSX2 texture dumps"),
                QStringLiteral("This ZIP has no dumps folder. Add your matching PCSX2 dumps to improve conversion?"))) {
                request.dumps = QFileDialog::getExistingDirectory(this,
                    QStringLiteral("Choose the PCSX2 dumps folder for this disc"),
                    settings.value(prefix + QStringLiteral("dumps")).toString());
                if (request.dumps.isEmpty())
                    return false;
                settings.setValue(prefix + QStringLiteral("dumps"), request.dumps);
            }
        }
        if (!bundled)
            settings.setValue(prefix + QStringLiteral("tool"), request.converter);
        settings.setValue(prefix + QStringLiteral("disc"), request.disc);
        return true;
    }

    void installRelease()
    {
        const auto *selected = selectedRelease();
        if (!selected || !selected->canDownload() || installerBusy_ || downloadReply_)
            return;
        if (selected->converted) {
            installCarsForGt3();
            return;
        }
        if (selected->game == QStringLiteral("gt4r") && !settleSharedGt4())
            return;
        // (what is chosen may have been set anew by the answer)
        if (selected = selectedRelease(); !selected)
            return;
        auto release = *selected;
        // An installed mod is updated where it is.
        const QStringList games = installedOnly_ && !release.target.isEmpty() ?
            QStringList{release.game == QStringLiteral("gt4r") && gt4FolderShared() ? sharedGt4Game() : release.target} : installGames(release.game);
        QStringList off;
        for (const QString &game : games)
            if (installedVersions_.value(game) == release.version)
                off.append(game);
        release.target = chooseGame(QStringLiteral("Install version"),
            QStringLiteral("Which game do you want to install %1 %2 for?").arg(release.name, release.version), games, off);
        if (release.target.isEmpty())
            return;
        const QString folder = entryFolder(release, true);
        if (folder.isEmpty())
            return;
        if (!confirmModChange(QStringLiteral("Install version"),
            QStringLiteral("Install %1 %2?\n\nMods folder: %3\n\nClose the game before changing mods.")
                .arg(release.name, release.version, phone ? gameProfile(release.target).label + QStringLiteral(" › mods") :
                    QDir::toNativeSeparators(folder))))
            return;
        auto archive = std::make_shared<QTemporaryDir>();
        if (!archive->isValid()) {
            statusBar()->showMessage(QStringLiteral("Could not create a temporary download folder."));
            return;
        }
        InstallRequest request{folder, QStringLiteral("install"), release, archive};
        if (converts(release) && !selectConversionInputs(request))
            return;
        download(request);
    }

    // A GT4 Revisited car mod as a GT3 Revisited one: downloaded, converted by the bundled gtcarport with the player's
    // Gran Turismo 3 disc (its cars lend what the GT4 cars' figures leave out), and installed under the key gt3r-<slug>.
    void installCarsForGt3()
    {
        const auto *selected = selectedRelease();
        if (!selected || !selected->canDownload() || installerBusy_ || downloadReply_)
            return;
        auto release = *selected;
        const QString converter = installer_.carPortProgram();
        if (converter.isEmpty()) {
            statusBar()->showMessage(QStringLiteral("The gtcarport converter is missing from this installation."));
            return;
        }
        const QString folder = gameFolder(QStringLiteral("gt3r"), true);
        if (folder.isEmpty())
            return;
        const QString disc = discImage(QStringLiteral("gt3r"), QStringLiteral("carport/gt3disc"),
            QStringLiteral("Choose your Gran Turismo 3 disc image"));
        if (disc.isEmpty())
            return;
        if (!confirmModChange(QStringLiteral("Install for GT3 Revisited"),
            QStringLiteral("Convert %1 %2 into GT3 Revisited cars and install them?\n\n"
                           "Each car keeps its own body, figures and pictures; a similar Gran Turismo 3 car lends its "
                           "suspension, brakes, tires and engine sound.\n\nMods folder: %3\nGran Turismo 3 disc: %4\n\nClose the game before changing mods.")
                .arg(release.name, release.version, phone ? gameProfile(QStringLiteral("gt3r")).label + QStringLiteral(" › mods") : QDir::toNativeSeparators(folder), discName(disc))))
            return;
        auto archive = std::make_shared<QTemporaryDir>();
        if (!archive->isValid()) {
            statusBar()->showMessage(QStringLiteral("Could not create a temporary download folder."));
            return;
        }
        release.game = QStringLiteral("gt3r");
        release.target.clear();
        InstallRequest request{folder, QStringLiteral("install"), release, archive};
        request.carPort = converter;
        request.disc = disc;
        download(request);
    }

    // Cars of the other game's disc for `game`: Gran Turismo 3's for GT4 Revisited, Gran Turismo 4's for GT3 Revisited,
    // chosen from that disc's list and converted by the bundled gtcarport with this game's disc for the cars they borrow
    // from. Each disc's cars install as one managed mod (key <game>-gt3-disc-cars-<serial> or -gt4-disc-cars-<serial>), so
    // cars of several discs (other regions') sit side by side; choosing again from the same disc replaces its set.
    // courses: the Gran Turismo 4 disc's courses for GT3 Revisited instead (key gt3r-gt4-disc-courses-<serial>).
    void chooseDiscCars(const QString &game, bool courses = false)
    {
        if (installerBusy_ || downloadReply_)
            return;
        const QString converter = installer_.carPortProgram();
        if (converter.isEmpty()) {
            statusBar()->showMessage(QStringLiteral("The gtcarport converter is missing from this installation."));
            return;
        }
        const bool specii = game == QStringLiteral("specii");
        if (specii && courses)
            return; // GT4 SpecII Revisited takes only GT3's cars
        const bool toGt4 = game == QStringLiteral("gt4r") || specii;
        const QString other = toGt4 ? QStringLiteral("gt3r") : QStringLiteral("gt4r");
        const QString folder = gameFolder(game, true);
        if (folder.isEmpty())
            return;
        const QString otherDisc = discImage(other, toGt4 ? QStringLiteral("carport/gt3disc") : QStringLiteral("carport/gt4disc"),
            toGt4 ? QStringLiteral("Choose your Gran Turismo 3 disc image (the cars to convert)") :
                    (courses ? QStringLiteral("Choose your Gran Turismo 4 disc image (the courses to convert)") :
                               QStringLiteral("Choose your Gran Turismo 4 disc image (the cars to convert)")));
        if (otherDisc.isEmpty())
            return;
        const QString ownDisc = discImage(game, specii ? QStringLiteral("carport/speciidisc") : toGt4 ? QStringLiteral("carport/gt4disc") : QStringLiteral("carport/gt3disc"),
            specii ? QStringLiteral("Choose your Gran Turismo 4 Online Public Beta disc image (the cars they borrow from)") :
            toGt4 ? QStringLiteral("Choose your Gran Turismo 4 disc image (the cars they borrow from)") :
                    (courses ? QStringLiteral("Choose your Gran Turismo 3 disc image (it lends the tire smoke)") :
                               QStringLiteral("Choose your Gran Turismo 3 disc image (the cars they borrow from)")));
        if (ownDisc.isEmpty())
            return;

        // The other disc's cars: label, name, maker, year per line (courses: label, name, surface).
        const QString what = courses ? QStringLiteral("courses") : QStringLiteral("cars");
        installerBusy_ = true;
        updateDownloadActions();
        statusBar()->showMessage(QStringLiteral("Reading the %1 of %2…").arg(what, discName(otherDisc)));
        installer_.runCarPort(courses ? QStringList{QStringLiteral("list-courses"), otherDisc} :
                QStringList{QStringLiteral("list"), toGt4 ? QStringLiteral("gt3") : QStringLiteral("gt4"), otherDisc},
            [this, game, courses, what, toGt4, folder, converter, ownDisc, otherDisc](int code, const QString &output, const QString &errors) {
                installerBusy_ = false;
                updateDownloadActions();
                QList<QStringList> cars;
                QString serial;
                for (const QString &line : output.split(u'\n', Qt::SkipEmptyParts)) {
                    if (line.startsWith(QStringLiteral("#disc\t"))) {
                        serial = line.section(u'\t', 1, 1).trimmed();
                        continue;
                    }
                    QStringList fields = line.trimmed().isEmpty() ? QStringList() : line.split(u'\t');
                    if (fields.size() >= 2 && !fields[0].trimmed().isEmpty()) {
                        while (fields.size() < 4)
                            fields.append(QString());
                        fields[0] = fields[0].trimmed();
                        cars.append(fields);
                    }
                }
                if (code != 0 || cars.isEmpty()) {
                    forgetDisc(otherDisc);
                    QMessageBox warning(QMessageBox::Warning, QStringLiteral("Disc %1").arg(what),
                        QStringLiteral("Could not read the %1 of %2.\n\n%3\n\nNext time you will be asked to choose the disc "
                                       "image again.").arg(what, discName(otherDisc), errors.trimmed()),
                        QMessageBox::Ok, this);
                    warning.setTextFormat(Qt::PlainText);
                    warning.exec();
                    statusBar()->clearMessage();
                    return;
                }
                statusBar()->clearMessage();
                pickDiscCars(game, toGt4, folder, converter, ownDisc, otherDisc, serial, cars, courses);
            });
    }

    void pickDiscCars(const QString &game, bool toGt4, const QString &folder, const QString &converter, const QString &ownDisc,
        const QString &otherDisc, const QString &serial, const QList<QStringList> &cars, bool courses)
    {
        const QString what = courses ? QStringLiteral("courses") : QStringLiteral("cars");
        // This disc's set: gt3_disc_cars_<serial> (gt3_disc_cars, the one set before 1.0.1, when the disc has no serial).
        QString suffix;
        for (const QChar c : serial.toLower())
            if ((c >= u'a' && c <= u'z') || (c >= u'0' && c <= u'9'))
                suffix += c;
        suffix.truncate(20);
        // GT4 SpecII Revisited's sets: specii_gt3_disc_cars_<serial>, apart from GT4 Revisited's in the folder they share.
        const QString prefix = game == QStringLiteral("specii") ? QStringLiteral("specii_") : QString();
        const QString base = prefix + (courses ? QStringLiteral("gt4_disc_courses") : toGt4 ? QStringLiteral("gt3_disc_cars") : QStringLiteral("gt4_disc_cars"));
        const QString own = suffix.isEmpty() ? base : base + u'_' + suffix;
        // The mods folder's entries under sub ("d name" or "f name" per line).
        auto entries = [&](const QString &sub) {
            QStringList lines;
#ifdef Q_OS_ANDROID
            const QString listed = QJniObject::callStaticMethod<jstring>("org/gtmods/manager/GameFolders", "list",
                "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;", androidContext().object(),
                QJniObject::fromString(folder).object<jstring>(),
                QJniObject::fromString(QStringLiteral("mods") + (sub.isEmpty() ? QString() : u'/' + sub)).object<jstring>()).toString();
            lines = listed.split(u'\n', Qt::SkipEmptyParts);
#else
            const QDir dir(sub.isEmpty() ? folder : QDir(folder).filePath(sub));
            for (const QFileInfo &info : dir.entryInfoList(QDir::Dirs | QDir::Files | QDir::NoDotAndDotDot))
                lines.append((info.isDir() ? QStringLiteral("d ") : QStringLiteral("f ")) + info.fileName());
#endif
            return lines;
        };
        auto carStems = [&](const QString &set) {
            QSet<QString> found;
            for (const QString &line : entries(set + u'/' + what))
                if (line.startsWith(QStringLiteral("f ")) && line.endsWith(QStringLiteral(".ini")))
                    found.insert(line.mid(2).chopped(4));
            return found;
        };
        // A converted car's file stem back to its label on the disc: <label>_gt3, or <label>_<GT4 disc serial>; a course's is
        // gt4_<label>.
        auto labelOf = [toGt4, courses](const QString &stem) {
            if (courses)
                return stem.startsWith(QStringLiteral("gt4_")) ? stem.mid(4) : QString();
            if (toGt4)
                return stem.endsWith(QStringLiteral("_gt3")) ? stem.chopped(4) : stem;
            const qsizetype cut = stem.lastIndexOf(u'_');
            return cut > 0 ? stem.left(cut) : stem;
        };
        // Cars another disc's set already installs: left out here, so a car is never in the game twice. Courses: any mod's
        // (the game lists a label once).
        QHash<QString, QString> elsewhere;
        for (const QString &line : entries(QString())) {
            const QString set = line.mid(2);
            const bool ours = set == base || set.startsWith(base + u'_');
            if (!line.startsWith(QStringLiteral("d ")) || set == own || set.startsWith(u'.'))
                continue;
            for (const QString &stem : carStems(set)) {
                // Another folder's cars count when they are this disc's conversions: a set the player renamed.
                if (!ours && !courses && !(toGt4 ? stem.endsWith(QStringLiteral("_gt3")) : !suffix.isEmpty() && stem.endsWith(u'_' + suffix)))
                    continue;
                elsewhere.insert(labelOf(stem), !ours ? QStringLiteral("mod ") + set :
                    set == base ? QStringLiteral("an earlier set") : QStringLiteral("disc ") + set.mid(base.size() + 1).toUpper());
            }
        }

        // Recognize installed cars for highlighting and optional reinstallation.
        const QSet<QString> stems = carStems(own);
        const bool installed = !stems.isEmpty();
        const bool additive = !courses;
        auto wasInstalled = [&](const QString &label) {
            if (courses)
                return stems.contains(QStringLiteral("gt4_") + label);
            if (toGt4)
                return stems.contains(label + QStringLiteral("_gt3"));
            const QRegularExpression own(QStringLiteral("^") + QRegularExpression::escape(label) + QStringLiteral("_[a-z0-9]+$"));
            for (const QString &stem : stems)
                if (own.match(stem).hasMatch())
                    return true;
            return false;
        };

        QDialog dialog(this);
        dialog.setWindowTitle(courses ? QStringLiteral("Gran Turismo 4 courses for GT3 Revisited") : toGt4 ? QStringLiteral("Gran Turismo 3 cars for ") + gameProfile(game).label : QStringLiteral("Gran Turismo 4 cars for GT3 Revisited"));
        dialog.resize(560, 640);
        if (phone)
            dialog.setWindowState(Qt::WindowMaximized); // a phone screen: the list fills it
        auto *layout = new QVBoxLayout(&dialog);
        auto *intro = new QLabel(courses ?
            QStringLiteral("Choose the courses of your Gran Turismo 4 disc to race on in GT3 Revisited. They appear in custom races and "
                           "the Event creator. GT3 Revisited 0.9.4 and older do not show added courses.") : toGt4 ?
            QStringLiteral("Choose the cars of your Gran Turismo 3 disc to drive in %1. Each keeps its own body, "
                           "colors, wheels, power, gearing and tires; the most similar Gran Turismo 4 car lends its lamps and driver.").arg(gameProfile(game).label) :
            QStringLiteral("Choose the cars of your Gran Turismo 4 disc to drive in GT3 Revisited. Each keeps its own body, "
                           "figures and pictures; a similar Gran Turismo 3 car lends its suspension, brakes, tires and engine sound."), &dialog);
        if (additive)
            intro->setText(intro->text() + QStringLiteral("\n\nInstalled cars are green and unticked. Select them only to reinstall. Other installed cars stay."));
        intro->setWordWrap(true);
        intro->setTextFormat(Qt::PlainText);
        layout->addWidget(intro);
        auto *search = new QLineEdit(&dialog);
        search->setPlaceholderText(QStringLiteral("Search %1").arg(what));
        search->setAccessibleName(QStringLiteral("Search %1").arg(what));
        search->setClearButtonEnabled(true);
        // Phones: the keyboard opens when the search box is tapped, not as soon as the list appears.
        if (phone)
            search->setFocusPolicy(Qt::ClickFocus);
        layout->addWidget(search);
        auto *list = new QListWidget(&dialog);
        list->setAccessibleName(QStringLiteral("Disc %1").arg(what));
        list->setUniformItemSizes(true);
        // Shown by name (with its maker and year), sorted; cars of the same name also show their labels.
        QList<QPair<QString, QString>> rows;
        QMap<QString, int> names;
        for (const QStringList &car : cars) {
            QString text = car[1].trimmed().isEmpty() ? car[0] : car[1].trimmed();
            if (courses) {
                if (!car[2].trimmed().isEmpty())
                    text += QStringLiteral(" (%1)").arg(car[2].trimmed());
            } else if (!car[2].trimmed().isEmpty() && !text.startsWith(car[2].trimmed(), Qt::CaseInsensitive))
                text = car[2].trimmed() + u' ' + text;
            if (car[3].trimmed().toInt() > 0)
                text += QStringLiteral(" (%1)").arg(car[3].trimmed());
            rows.append({text, car[0]});
            ++names[text.toCaseFolded()];
        }
        std::sort(rows.begin(), rows.end(), [](const auto &a, const auto &b) {
            const int c = QString::localeAwareCompare(a.first.toCaseFolded(), b.first.toCaseFolded());
            return c != 0 ? c < 0 : a.second < b.second;
        });
        for (const auto &[shown, label] : rows) {
            const QString text = names.value(shown.toCaseFolded()) > 1 ? QStringLiteral("%1 [%2]").arg(shown, label) : shown;
            const QStringList car{label};
            auto *row = new QListWidgetItem(text, list);
            row->setData(Qt::UserRole, car[0]);
            row->setToolTip(car[0]);
            if (!phone)
                row->setFlags(row->flags() | Qt::ItemIsUserCheckable);
            row->setCheckState(!additive && wasInstalled(car[0]) ? Qt::Checked : Qt::Unchecked);
            row->setData(Qt::UserRole + 1, wasInstalled(car[0]));
            if (additive && wasInstalled(car[0])) {
                row->setText(text + QStringLiteral(" — installed (select to reinstall)"));
                row->setForeground(QColor(QStringLiteral("#69d5b3")));
                row->setToolTip(car[0] + QStringLiteral("\nAlready installed. Select to reinstall; leave unticked to keep it."));
            }
            if (elsewhere.contains(car[0]) && !wasInstalled(car[0])) {
                row->setText(text + QStringLiteral(" — installed from %1").arg(elsewhere.value(car[0])));
                row->setFlags(row->flags() & ~(Qt::ItemIsEnabled | Qt::ItemIsUserCheckable));
            }
        }
        if (phone) {
            // A finger chooses a car by its row: the check box alone is too small a target.
            fingerScrolling(list);
            auto *checks = new LargeCheckStyle;
            checks->setParent(list);
            list->setStyle(checks);
            const QSize tall(0, list->fontMetrics().height() * 2);
            for (int i = 0; i < list->count(); ++i)
                list->item(i)->setSizeHint(tall);
            connect(list, &QListWidget::itemClicked, list, [](QListWidgetItem *row) {
                if (!(row->flags() & Qt::ItemIsEnabled))
                    return; // a car another mod installed stays as it is
                row->setCheckState(row->checkState() == Qt::Checked ? Qt::Unchecked : Qt::Checked);
            });
        }
        layout->addWidget(list, 1);
        auto *tools = new QHBoxLayout();
        auto *all = new QPushButton(QStringLiteral("Select all"), &dialog);
        auto *none = new QPushButton(QStringLiteral("Select none"), &dialog);
        auto *count = new QLabel(&dialog);
        tools->addWidget(all);
        tools->addWidget(none);
        tools->addStretch(1);
        tools->addWidget(count);
        layout->addLayout(tools);
        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, &dialog);
        buttons->button(QDialogButtonBox::Ok)->setText(QStringLiteral("Install"));
        // Installed cars come out one by one: tick them, then Remove selected (Rollback brings them back).
        bool removing = false;
        QPushButton *remove = nullptr;
        if (additive && installed) {
            auto *onlyInstalled = new QCheckBox(QStringLiteral("Show installed cars only"), &dialog);
            onlyInstalled->setAccessibleName(QStringLiteral("Show installed cars only"));
            connect(onlyInstalled, &QCheckBox::toggled, &dialog, [list, search](bool only) {
                const QString needle = search->text().trimmed();
                for (int i = 0; i < list->count(); ++i) {
                    QListWidgetItem *row = list->item(i);
                    const bool match = needle.isEmpty() || row->text().contains(needle, Qt::CaseInsensitive) ||
                        row->data(Qt::UserRole).toString().contains(needle, Qt::CaseInsensitive);
                    row->setHidden(!match || (only && !row->data(Qt::UserRole + 1).toBool()));
                }
            });
            layout->addWidget(onlyInstalled);
            remove = buttons->addButton(QStringLiteral("Remove selected"), QDialogButtonBox::ActionRole);
            remove->setToolTip(QStringLiteral("Uninstall the ticked installed cars and keep the rest"));
            connect(remove, &QPushButton::clicked, &dialog, [&dialog, &removing] {
                removing = true;
                dialog.accept();
            });
        }
        layout->addWidget(buttons);
        auto chosen = [list] {
            QStringList labels;
            for (int i = 0; i < list->count(); ++i)
                if (list->item(i)->checkState() == Qt::Checked && (list->item(i)->flags() & Qt::ItemIsEnabled))
                    labels.append(list->item(i)->data(Qt::UserRole).toString());
            return labels;
        };
        auto recount = [list, count, buttons, chosen, installed, additive, remove] {
            const qsizetype n = chosen().size();
            if (remove) {
                bool any = false;
                for (int i = 0; i < list->count(); ++i)
                    any = any || (list->item(i)->checkState() == Qt::Checked && list->item(i)->data(Qt::UserRole + 1).toBool());
                remove->setEnabled(any);
            }
            count->setText(QStringLiteral("%1 of %2 chosen").arg(n).arg(list->count()));
            buttons->button(QDialogButtonBox::Ok)->setText(n == 0 && installed && !additive ? QStringLiteral("Remove all") : QStringLiteral("Install"));
            buttons->button(QDialogButtonBox::Ok)->setEnabled(n > 0 || (installed && !additive));
        };
        // Select all / none act on the cars the search shows.
        auto mark = [list, recount](Qt::CheckState state) {
            for (int i = 0; i < list->count(); ++i)
                if (!list->item(i)->isHidden() && (list->item(i)->flags() & Qt::ItemIsEnabled))
                    list->item(i)->setCheckState(state);
            recount();
        };
        connect(all, &QPushButton::clicked, &dialog, [mark] { mark(Qt::Checked); });
        connect(none, &QPushButton::clicked, &dialog, [mark] { mark(Qt::Unchecked); });
        connect(list, &QListWidget::itemChanged, &dialog, [recount] { recount(); });
        connect(search, &QLineEdit::textChanged, &dialog, [list](const QString &text) {
            const QString needle = text.trimmed();
            for (int i = 0; i < list->count(); ++i) {
                QListWidgetItem *row = list->item(i);
                row->setHidden(!needle.isEmpty() && !row->text().contains(needle, Qt::CaseInsensitive) &&
                               !row->data(Qt::UserRole).toString().contains(needle, Qt::CaseInsensitive));
            }
        });
        connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
        connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
        recount();
        if (dialog.exec() != QDialog::Accepted)
            return;

        QStringList labels = chosen();
        CatalogEntry entry;
        entry.game = game;
        entry.slug = own.mid(prefix.size()).replace(u'_', u'-');
        entry.name = (courses ? QStringLiteral("Gran Turismo 4 courses") : toGt4 ? QStringLiteral("Gran Turismo 3 cars") : QStringLiteral("Gran Turismo 4 cars")) +
                     (serial.isEmpty() ? QString() : QStringLiteral(" (%1)").arg(serial));
        entry.version = QStringLiteral("1");
        const GameProfile &profile = gameProfile(game);
        if (removing) {
            // The ticked installed cars, by their file names in the set's cars folder.
            QStringList files, names;
            for (int i = 0; i < list->count(); ++i) {
                const QListWidgetItem *row = list->item(i);
                if (row->checkState() != Qt::Checked || !row->data(Qt::UserRole + 1).toBool())
                    continue;
                const QString label = row->data(Qt::UserRole).toString();
                for (const QString &stem : stems)
                    if (labelOf(stem) == label)
                        files.append(stem);
                names.append(row->text().section(QStringLiteral(" — "), 0, 0));
            }
            if (files.isEmpty())
                return;
            if (!confirmModChange(QStringLiteral("Remove disc cars"),
                QStringLiteral("Remove %1 from %2?\n\n%3\n\nThe other cars stay. Rollback brings these back. Close the game before changing mods.")
                    .arg(files.size() == 1 ? QStringLiteral("this car") : QStringLiteral("these %1 cars").arg(files.size()), profile.label,
                         names.join(u'\n'))))
                return;
            installerBusy_ = true;
            updateDownloadActions();
            statusBar()->showMessage(QStringLiteral("Removing %1 cars…").arg(files.size()));
            installer_.run(folder, {QStringLiteral("-operation"), QStringLiteral("remove-cars"), QStringLiteral("-key"),
                    installKey(entry), QStringLiteral("-cars"), files.join(u',')},
                [this, n = files.size(), label = profile.label](int code, const QJsonObject &, const QString &error) {
                    installerBusy_ = false;
                    updateDownloadActions();
                    statusBar()->showMessage(code == 0 ? QStringLiteral("Removed %1 cars from %2.").arg(n).arg(label) :
                        error.isEmpty() ? QStringLiteral("The mod installer failed.") : error);
                    if (code == 0 && installedOnly_)
                        loadInstalledCatalog();
                });
            return;
        }
        if (labels.isEmpty()) {
            if (additive)
                return;
            if (confirmModChange(QStringLiteral("Remove disc %1").arg(what),
                QStringLiteral("Remove all the converted %1 from %2? Close the game before changing mods.").arg(entry.name, profile.label)))
                runInstallOperation(InstallRequest{folder, QStringLiteral("uninstall"), entry, {}});
            return;
        }
        if (labels.size() == list->count())
            labels = {QStringLiteral("all")};
        const qsizetype n = labels == QStringList{QStringLiteral("all")} ? list->count() : labels.size();
        if (!confirmModChange(QStringLiteral("Install disc %1").arg(what),
            QStringLiteral("Convert %1 %2 and install %3 in %4?\n\n%11 Converting can "
                           "take a few minutes for many %10.\n\nMods folder: %5\n%6: %7\n%8: %9\n\nClose the game before changing mods.")
                .arg(n).arg(n == 1 ? what.chopped(1) : what, n == 1 ? QStringLiteral("it") : QStringLiteral("them"),
                     profile.label, phone ? profile.label + QStringLiteral(" › mods") : QDir::toNativeSeparators(folder),
                     toGt4 ? QStringLiteral("Gran Turismo 3 disc") : QStringLiteral("Gran Turismo 4 disc"), discName(otherDisc),
                     prefix.isEmpty() ? (toGt4 ? QStringLiteral("Gran Turismo 4 disc") : QStringLiteral("Gran Turismo 3 disc")) : QStringLiteral("GT4 Online Public Beta disc"))
                .arg(discName(ownDisc), what, additive ? QStringLiteral("Only selected cars are converted. Existing cars stay; selected installed cars are reinstalled.") : QStringLiteral("They replace the courses installed before from this disc; courses from your other discs stay."))))
            return;
        InstallRequest request{folder, QStringLiteral("install"), entry, {}};
        request.carPort = converter;
        request.disc = ownDisc;
        request.discCourses = courses;
        request.otherDisc = otherDisc;
        request.discCars = labels;
        runInstallOperation(request);
    }

    void changeInstalled(const QString &operation)
    {
        const auto *selected = selection();
        const bool rollback = operation == QStringLiteral("rollback");
        const auto &versions = rollback ? previousVersions_ : installedVersions_;
        if (!selected || versions.isEmpty() || installerBusy_ || downloadReply_)
            return;
        auto entry = *selected;
        entry.target = chooseGame(rollback ? QStringLiteral("Roll back") : QStringLiteral("Uninstall"),
            (rollback ? QStringLiteral("Roll back %1 in which game?") : QStringLiteral("Uninstall %1 from which game?")).arg(entry.name),
            versions.keys());
        if (entry.target.isEmpty())
            return;
        const QString folder = entryFolder(entry, false);
        if (folder.isEmpty())
            return;
        const QString message = rollback ?
            QStringLiteral("Restore %1 %2? Close the game before changing mods.").arg(entry.name, versions.value(entry.target)) :
            QStringLiteral("Uninstall %1 and its saved rollback version? Close the game before changing mods.").arg(entry.name);
        if (confirmModChange(rollback ? QStringLiteral("Roll back") : QStringLiteral("Uninstall"), message)) {
            runInstallOperation(InstallRequest{folder, operation, entry, {}});
        }
    }

    // A managed installation to validate: its name, game and folders.
    struct ValidationTarget {
        QString name, game;
        QStringList folders;
    };

    static ValidationTarget validationTarget(const QString &modsFolder, const QJsonObject &item)
    {
        const QString key = item.value(QStringLiteral("key")).toString();
        const auto [game, slug] = splitInstallKey(key);
        ValidationTarget target{slug, game, {}};
        for (const auto folder : item.value(QStringLiteral("current")).toObject().value(QStringLiteral("folders")).toArray()) {
            const QString id = folder.toObject().value(QStringLiteral("id")).toString();
            target.folders.append(QDir(modsFolder).filePath(id));
            if (target.folders.size() == 1)
                target.name = id;
        }
        return target;
    }

    // Validate…: every managed installation of every game, the player ticks the ones to check.
    void chooseModsToValidate()
    {
        if (installerBusy_ || !installer_.available() || !settleSharedGt4())
            return;
        QMap<QString, QStringList> folders;
        for (const QString &key : gameKeys())
            if (const QString folder = ownGameFolder(key, false); !folder.isEmpty())
                folders[folder].append(key);
        if (folders.isEmpty()) {
            statusBar()->showMessage(QStringLiteral("No game mods folders were found."));
            return;
        }
        auto targets = std::make_shared<QList<ValidationTarget>>();
        auto remaining = std::make_shared<int>(folders.size());
        statusBar()->showMessage(QStringLiteral("Reading installed mods…"));
        for (auto folder = folders.cbegin(); folder != folders.cend(); ++folder) {
            installer_.run(folder.key(), {}, [this, targets, remaining, path = folder.key(), games = folder.value()](int code, const QJsonObject &result, const QString &) {
                if (code == 0)
                    for (const auto value : result.value(QStringLiteral("installed")).toArray())
                        if (auto target = validationTarget(path, value.toObject()); !target.folders.isEmpty()) {
                            target.game = gameInFolder(target.game, games);
                            if (!target.game.isEmpty())
                                targets->append(target);
                        }
                if (--*remaining == 0) {
                    statusBar()->clearMessage();
                    pickModsToValidate(*targets);
                }
            });
        }
    }

    void pickModsToValidate(QList<ValidationTarget> targets)
    {
        if (targets.isEmpty()) {
            statusBar()->showMessage(QStringLiteral("No mods installed by GT Mod Manager."));
            return;
        }
        std::sort(targets.begin(), targets.end(), [](const auto &a, const auto &b) {
            return a.game != b.game ? a.game < b.game : QString::localeAwareCompare(a.name, b.name) < 0;
        });
        QDialog dialog(this);
        dialog.setWindowTitle(QStringLiteral("Validate installed mods"));
        dialog.resize(520, 600);
        auto *layout = new QVBoxLayout(&dialog);
        auto *intro = new QLabel(QStringLiteral("Tick the mods to check. Each is checked by the rules of the game it is installed for: its cars or bikes, the "
                                                "files they name and their donors (when the game's disc is known), and for GT4 SpecII Revisited and Tourist "
                                                "Trophy: R-Spec also courses, race displays and more. The game's own tool loads the cars when it is installed."), &dialog);
        intro->setWordWrap(true);
        layout->addWidget(intro);
        auto *search = new QLineEdit(&dialog);
        search->setPlaceholderText(QStringLiteral("Search mods"));
        search->setClearButtonEnabled(true);
        layout->addWidget(search);
        auto *list = new QListWidget(&dialog);
        list->setAccessibleName(QStringLiteral("Mods to validate"));
        for (int i = 0; i < targets.size(); ++i) {
            auto *row = new QListWidgetItem(targets[i].name + QStringLiteral("  ·  ") + gameProfile(targets[i].game).label, list);
            row->setFlags(row->flags() | Qt::ItemIsUserCheckable);
            row->setCheckState(Qt::Checked);
            row->setData(Qt::UserRole, i);
        }
        layout->addWidget(list, 1);
        auto *tools = new QHBoxLayout();
        auto *all = new QPushButton(QStringLiteral("Select all"), &dialog);
        auto *none = new QPushButton(QStringLiteral("Select none"), &dialog);
        auto *count = new QLabel(&dialog);
        tools->addWidget(all);
        tools->addWidget(none);
        tools->addStretch(1);
        tools->addWidget(count);
        layout->addLayout(tools);
        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, &dialog);
        buttons->button(QDialogButtonBox::Ok)->setText(QStringLiteral("Validate"));
        layout->addWidget(buttons);
        auto recount = [list, count, buttons] {
            int n = 0;
            for (int i = 0; i < list->count(); ++i)
                n += list->item(i)->checkState() == Qt::Checked;
            count->setText(QStringLiteral("%1 of %2 chosen").arg(n).arg(list->count()));
            buttons->button(QDialogButtonBox::Ok)->setEnabled(n > 0);
        };
        auto mark = [list, recount](Qt::CheckState state) {
            for (int i = 0; i < list->count(); ++i)
                if (!list->item(i)->isHidden())
                    list->item(i)->setCheckState(state);
            recount();
        };
        connect(all, &QPushButton::clicked, &dialog, [mark] { mark(Qt::Checked); });
        connect(none, &QPushButton::clicked, &dialog, [mark] { mark(Qt::Unchecked); });
        connect(list, &QListWidget::itemChanged, &dialog, [recount] { recount(); });
        connect(search, &QLineEdit::textChanged, &dialog, [list](const QString &text) {
            for (int i = 0; i < list->count(); ++i)
                list->item(i)->setHidden(!text.trimmed().isEmpty() && !list->item(i)->text().contains(text.trimmed(), Qt::CaseInsensitive));
        });
        connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
        connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
        recount();
        if (dialog.exec() != QDialog::Accepted)
            return;
        QList<ValidationTarget> chosen;
        for (int i = 0; i < list->count(); ++i)
            if (list->item(i)->checkState() == Qt::Checked)
                chosen.append(targets[list->item(i)->data(Qt::UserRole).toInt()]);
        validateMods(chosen, false);
    }

    // Checks the mods: first each game's disc cars (for donors), then the files, then the game's own tool. A report follows;
    // quiet: only when there are problems (after an install).
    void validateMods(const QList<ValidationTarget> &targets, bool quiet)
    {
#ifdef Q_OS_ANDROID
        Q_UNUSED(targets);
        Q_UNUSED(quiet);
#else
        if (targets.isEmpty())
            return;
        QStringList games;
        for (const auto &target : targets)
            if (!games.contains(target.game))
                games.append(target.game);
        auto discCars = std::make_shared<QHash<QString, QSet<QString>>>();
        auto remaining = std::make_shared<int>(games.size());
        if (!quiet)
            statusBar()->showMessage(QStringLiteral("Validating %1 mods…").arg(targets.size()));
        for (const QString &game : games) {
            auto done = [this, game, discCars, remaining, targets, quiet](const QSet<QString> &labels) {
                discCars->insert(game, labels);
                if (--*remaining == 0)
                    validateWithTools(targets, *discCars, quiet);
            };
            carSpecs(game, false, [this, game, done](const QList<CarSpec> &cars, const QString &) {
                QSet<QString> labels;
                for (const CarSpec &car : cars)
                    labels.insert(car.label);
                const QString tool = game == QStringLiteral("specii") ? QStandardPaths::findExecutable(QStringLiteral("gt4tool-specii")) : QString();
                const QString disc = knownDisc(game);
                if (!labels.isEmpty() || tool.isEmpty() || disc.isEmpty()) {
                    done(labels);
                    return;
                }
                // GT4 SpecII Revisited's own tool lists the cars of a patched disc: "  937  ac_427_sc_66  ac__0014 …".
                auto *process = new QProcess(this);
                connect(process, &QProcess::errorOccurred, this, [process, done](QProcess::ProcessError error) {
                    if (error == QProcess::FailedToStart) {
                        process->deleteLater();
                        done({});
                    }
                });
                connect(process, &QProcess::finished, this, [process, done] {
                    static const QRegularExpression row(QStringLiteral("^\\s*\\d+\\s+([a-z0-9_]+)\\s"), QRegularExpression::MultilineOption);
                    QSet<QString> found;
                    auto rows = row.globalMatch(QString::fromUtf8(process->readAllStandardOutput()));
                    while (rows.hasNext())
                        found.insert(rows.next().captured(1));
                    process->deleteLater();
                    done(found);
                });
                process->start(tool, {QStringLiteral("db"), disc, QStringLiteral("cars")});
            });
        }
#endif
    }

    void validateWithTools(const QList<ValidationTarget> &targets, const QHash<QString, QSet<QString>> &discCars, bool quiet)
    {
        // The game's own tool, when it is installed, loads each folder's cars (gt3tool / gt4tool modcar <disc> <folder>).
        struct Job { QString tool, disc, folder; int target; };
        auto jobs = std::make_shared<QList<Job>>();
        auto toolErrors = std::make_shared<QHash<int, QStringList>>();
        for (int i = 0; i < targets.size(); ++i) {
            const auto &target = targets[i];
            // (Tourist Trophy: R-Spec has no such tool; its disc is not known either)
            const QString tool = QStandardPaths::findExecutable(target.game == QStringLiteral("gt3r") ? QStringLiteral("gt3tool") :
                target.game == QStringLiteral("specii") ? QStringLiteral("gt4tool-specii") : QStringLiteral("gt4tool"));
            const QString disc = knownDisc(target.game);
            for (const QString &folder : target.folders)
                if (!tool.isEmpty() && !disc.isEmpty() && QDir(folder).exists(QStringLiteral("cars")))
                    jobs->append({tool, disc, folder, i});
        }
        auto finish = [this, targets, discCars, quiet, toolErrors] {
            int bad = 0;
            QStringList lines;
            for (int i = 0; i < targets.size(); ++i) {
                const auto &target = targets[i];
                QStringList own;
                const QSet<QString> cars = discCars.value(target.game);
                for (const QString &folder : target.folders) {
                    for (const ModFinding &finding : checkModFolder(folder, target.game, cars.isEmpty() ? nullptr : &cars)) {
                        const QString where = QFileInfo(folder).fileName() + (finding.file.isEmpty() ? QString() : u'/' + finding.file);
                        for (const QString &error : finding.errors)
                            own.append(QStringLiteral("  ✗ %1: %2").arg(where, error));
                        for (const QString &warning : finding.warnings)
                            own.append(QStringLiteral("  ! %1: %2").arg(where, warning));
                    }
                }
                for (const QString &error : toolErrors->value(i))
                    own.append(QStringLiteral("  ✗ ") + error);
                const bool failed = std::any_of(own.cbegin(), own.cend(), [](const QString &l) { return l.startsWith(QStringLiteral("  ✗")); });
                bad += failed;
                lines.append(QStringLiteral("%1 %2 (%3)").arg(failed ? QStringLiteral("✗") : own.isEmpty() ? QStringLiteral("✓") : QStringLiteral("!"),
                                                             target.name, gameProfile(target.game).label));
                lines += own;
            }
            statusBar()->showMessage(bad ? QStringLiteral("%1 of %2 mods have problems.").arg(bad).arg(targets.size()) :
                                           QStringLiteral("Validated %1 mods: no problems found.").arg(targets.size()));
            if (quiet && bad == 0)
                return;
            QStringList unchecked;
            for (const auto &target : targets)
                if (discGameKeys().contains(target.game) && discCars.value(target.game).isEmpty() && !unchecked.contains(gameProfile(target.game).label))
                    unchecked.append(gameProfile(target.game).label);
            QDialog dialog(this);
            dialog.setWindowTitle(quiet ? QStringLiteral("The installed mod has problems") : QStringLiteral("Validation report"));
            dialog.resize(680, 520);
            auto *layout = new QVBoxLayout(&dialog);
            auto *summary = new QLabel(bad ? QStringLiteral("%1 of %2 mods have problems that can stop the game loading them (✗). "
                                                            "Warnings (!) are things the game ignores.").arg(bad).arg(targets.size()) :
                                             QStringLiteral("No problems found in %1 mods.").arg(targets.size()), &dialog);
            summary->setWordWrap(true);
            layout->addWidget(summary);
            if (!unchecked.isEmpty()) {
                auto *note = new QLabel(QStringLiteral("Donor cars were not checked for %1: its disc is not chosen under Discs, or the app cannot read it.").arg(unchecked.join(QStringLiteral(", "))), &dialog);
                note->setWordWrap(true);
                layout->addWidget(note);
            }
            auto *text = new QPlainTextEdit(lines.join(u'\n'), &dialog);
            text->setReadOnly(true);
            text->setAccessibleName(QStringLiteral("Validation report"));
            layout->addWidget(text, 1);
            auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close, &dialog);
            connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
            layout->addWidget(buttons);
            dialog.exec();
        };
        auto next = std::make_shared<std::function<void()>>();
        *next = [this, jobs, toolErrors, finish, next] {
            if (jobs->isEmpty()) {
                finish();
                *next = nullptr; // (breaks the cycle)
                return;
            }
            const Job job = jobs->takeFirst();
            auto *process = new QProcess(this);
            process->setProcessChannelMode(QProcess::MergedChannels);
            connect(process, &QProcess::finished, this, [process, job, toolErrors, next](int code, QProcess::ExitStatus status) {
                const QString output = QString::fromUtf8(process->readAll());
                process->deleteLater();
                if (status != QProcess::NormalExit || code != 0) {
                    QStringList tail = output.trimmed().split(u'\n');
                    tail = tail.mid(qMax(0, tail.size() - 4));
                    (*toolErrors)[job.target].append(QStringLiteral("%1: the game's tool could not load it (%2)%3").arg(
                        QFileInfo(job.folder).fileName(), status != QProcess::NormalExit ? QStringLiteral("it crashed") : QStringLiteral("exit %1").arg(code),
                        tail.isEmpty() ? QString() : QStringLiteral(": ") + tail.join(QStringLiteral(" / "))));
                }
                (*next)();
            });
            connect(process, &QProcess::errorOccurred, this, [process, next](QProcess::ProcessError error) {
                if (error == QProcess::FailedToStart) {
                    process->deleteLater();
                    (*next)();
                }
            });
            QTimer::singleShot(120000, process, [process] { process->kill(); });
            process->start(job.tool, {QStringLiteral("modcar"), job.disc, job.folder});
        };
        (*next)();
    }

    void runInstallOperation(const InstallRequest &request, bool acceptOverlap = false)
    {
        // The game reads its mods folder only when it starts: a change made while it runs shows up only after a restart,
        // and one it is reading can be half there.
        const GameProfile &game = gameProfile(targetGame(request.entry));
        while (!acceptOverlap && game.running()) {
            QMessageBox prompt(QMessageBox::Warning, QStringLiteral("%1 is running").arg(game.label),
                QStringLiteral("%1 is open. It only finds mods when it starts, so this change will not show up until you "
                               "restart it.\n\nClose %1, then choose Retry.").arg(game.label),
                QMessageBox::Retry | QMessageBox::Ignore | QMessageBox::Cancel, this);
            prompt.button(QMessageBox::Ignore)->setText(QStringLiteral("Continue anyway"));
            prompt.setTextFormat(Qt::PlainText);
            prompt.setDefaultButton(QMessageBox::Retry);
            const int answer = prompt.exec();
            if (answer == QMessageBox::Ignore)
                break;
            if (answer != QMessageBox::Retry) {
                statusBar()->showMessage(QStringLiteral("Mod change cancelled: %1 is running.").arg(game.label));
                updateDownloadActions();
                if (request.done)
                    request.done(false);
                return;
            }
        }
        installerBusy_ = true;
        ++installationRequest_;
        updateDownloadActions();
        statusBar()->showMessage(!request.discCars.isEmpty() ? QStringLiteral("Converting disc %1 for %2 and applying mod changes… (this can take a while)")
                .arg(request.discCourses ? QStringLiteral("courses") : QStringLiteral("cars"), game.label) :
            !request.carPort.isEmpty() ? QStringLiteral("Converting cars for GT3 Revisited and applying mod changes…") :
            !request.converter.isEmpty() ?
            QStringLiteral("Converting PCSX2 textures and applying mod changes…") : QStringLiteral("Applying mod changes…"));
        QStringList arguments{QStringLiteral("-operation"), request.operation, QStringLiteral("-key"), installKey(request.entry),
                              // whose rules the installer goes by: GT4 SpecII Revisited's mods have GT4 Revisited's keys
                              QStringLiteral("-game"), targetGame(request.entry)};
        if (!request.discCars.isEmpty()) {
            arguments << QStringLiteral("-version") << request.entry.version << QStringLiteral("-disc-cars")
                      << QStringLiteral("-other-disc") << request.otherDisc << QStringLiteral("-cars") << request.discCars.join(u',');
        }
        if (request.archive) {
            arguments << QStringLiteral("-version") << request.entry.version
                      << QStringLiteral("-archive") << request.archive->filePath(QStringLiteral("mod.zip"))
                      << QStringLiteral("-sha256") << QString::fromLatin1(request.entry.checksum.toHex());
        }
        if (!request.converter.isEmpty()) {
            arguments << QStringLiteral("-pcsx2-converter") << request.converter
                      << QStringLiteral("-disc") << request.disc;
            if (!request.dumps.isEmpty())
                arguments << QStringLiteral("-dumps") << request.dumps;
        }
        if (!request.carPort.isEmpty())
            arguments << QStringLiteral("-car-port") << request.carPort << QStringLiteral("-disc") << request.disc;
        if (acceptOverlap)
            arguments << QStringLiteral("-allow-overlaps");
        installer_.run(request.folder, arguments, [this, request](int code, const QJsonObject &result, const QString &error) {
            if (code == 2) {
                QStringList conflicts;
                for (const auto value : result.value(QStringLiteral("conflicts")).toArray())
                    conflicts.append(value.toString());
                QMessageBox warning(QMessageBox::Warning, QStringLiteral("Overlapping mod content"),
                    QStringLiteral("These mods change some of the same game assets. Continue anyway?"),
                    QMessageBox::Yes | QMessageBox::No, this);
                warning.setDetailedText(conflicts.join(u'\n'));
                warning.setDefaultButton(QMessageBox::No);
                if (warning.exec() == QMessageBox::Yes) {
                    runInstallOperation(request, true);
                    return;
                }
                statusBar()->showMessage(QStringLiteral("Mod changes canceled."));
            } else if (code != 0) {
                // (A conversion that failed forgets its discs: the next attempt asks for them, a wrong region's for one.)
                QString text = error;
                if (!request.disc.isEmpty() || !request.otherDisc.isEmpty()) {
                    forgetDisc(request.disc), forgetDisc(request.otherDisc);
                    text += QStringLiteral("\n\nNext time you will be asked to choose the disc image again.");
                }
                QMessageBox warning(QMessageBox::Warning, QStringLiteral("Mod change failed"), text, QMessageBox::Ok, this);
                warning.setTextFormat(Qt::PlainText);
                warning.exec();
                statusBar()->showMessage(error);
            } else {
                statusBar()->showMessage(!request.discCars.isEmpty() ? QStringLiteral("Disc %1 installed for %2.")
                        .arg(request.discCourses ? QStringLiteral("courses") : QStringLiteral("cars"), gameProfile(request.entry.game).label) :
                    !request.carPort.isEmpty() ?
                    QStringLiteral("Cars installed for GT3 Revisited. Find them under Installed mods.") : QStringLiteral("Mod changes applied."));
            }
            installerBusy_ = false;
            if (installedOnly_ && code == 0)
                loadCatalog();
            else
                refreshInstalled();
            if (code == 0)
                findUpdates();
            if (code == 0 && !request.done && !request.carPort.isEmpty() && request.operation == QStringLiteral("install"))
                showCarsInstalled(request, result);
            // Every install is validated: a report appears only when something would stop the game loading it.
            if (code == 0 && request.operation == QStringLiteral("install")) {
                const QString key = request.discCars.isEmpty() && !request.carPort.isEmpty() ? QStringLiteral("gt3r-") + request.entry.slug :
                                                                                                installKey(request.entry);
                for (const auto value : result.value(QStringLiteral("installed")).toArray())
                    if (const auto item = value.toObject(); item.value(QStringLiteral("key")).toString() == key) {
                        auto target = validationTarget(request.folder, item);
                        if (!request.entry.target.isEmpty())
                            target.game = request.entry.target;
                        validateMods({target}, true);
                    }
            }
            if (request.done)
                request.done(code == 0);
        });
    }

    // The converted pack is in GT3 Revisited's mods folder: says so, with the converter's count from the report it
    // leaves in each installed folder (car-conversion-log.txt).
    void showCarsInstalled(const InstallRequest &request, const QJsonObject &result)
    {
        const QString what = request.discCourses ? QStringLiteral("courses") : QStringLiteral("cars");
        int converted = 0, failed = 0;
        bool counted = false;
        const QRegularExpression summary(QStringLiteral("(\\d+) (?:cars|courses) converted, (\\d+) not"));
        for (const auto item : result.value(QStringLiteral("installed")).toArray()) {
            if (item.toObject().value(QStringLiteral("key")).toString() != (request.discCars.isEmpty() ? QStringLiteral("gt3r-") + request.entry.slug : installKey(request.entry)))
                continue;
            for (const auto folder : item.toObject().value(QStringLiteral("current")).toObject().value(QStringLiteral("folders")).toArray()) {
                QFile report(QDir(request.folder).filePath(folder.toObject().value(QStringLiteral("id")).toString() +
                    QStringLiteral("/car-conversion-log.txt")));
                if (!report.open(QIODevice::ReadOnly))
                    continue;
                const auto match = summary.match(QString::fromUtf8(report.readAll()));
                if (match.hasMatch())
                    converted += match.captured(1).toInt(), failed += match.captured(2).toInt(), counted = true;
            }
        }
        const GameProfile &game = gameProfile(request.discCars.isEmpty() ? QStringLiteral("gt3r") : request.entry.game);
        QString text = !request.discCars.isEmpty() ? QStringLiteral("Your chosen %1 have been converted and installed in %2.").arg(what, game.label) :
            QStringLiteral("%1 %2 has been converted and installed in GT3 Revisited.").arg(request.entry.name, request.entry.version);
        if (counted)
            text += failed ? QStringLiteral("\n\n%1 %2 converted, %3 could not be converted.").arg(converted).arg(what).arg(failed)
                           : QStringLiteral("\n\n%1 %2 converted.").arg(converted).arg(what);
        text += (request.discCourses ? QStringLiteral("\n\nStart %1 to find them in custom races and the Event creator. Version 0.9.4 and older do not show added courses.") :
            QStringLiteral("\n\nStart %1 to find the cars at their makers' dealers.")).arg(game.label);
        QMessageBox done(QMessageBox::Information, QStringLiteral("Install complete"), text, QMessageBox::Ok, this);
        done.setTextFormat(Qt::PlainText);
        done.exec();
    }

    void download(const InstallRequest &installRequest = {})
    {
        const auto *selected = selectedRelease();
        if ((!installRequest.archive && (!selected || !selected->canDownload())) || downloadReply_ || installerBusy_) {
            if (installRequest.done)
                installRequest.done(false);
            return;
        }
        const auto entry = installRequest.archive ? installRequest.entry : *selected;
        QString path;
        if (installRequest.archive) {
            path = installRequest.archive->filePath(QStringLiteral("mod.zip"));
        } else {
            const QString filename = entry.slug + u'-' + entry.version + QStringLiteral(".zip");
            const QString suggested = QDir(QStandardPaths::writableLocation(QStandardPaths::DownloadLocation)).filePath(filename);
            path = QFileDialog::getSaveFileName(this, QStringLiteral("Save mod ZIP"), suggested, QStringLiteral("ZIP archives (*.zip)"));
            if (path.isEmpty())
                return;
        }

        auto transfer = std::make_shared<Transfer>(path, entry);
        if (!transfer->file.open(QIODevice::WriteOnly)) {
            statusBar()->showMessage(transfer->file.errorString());
            if (installRequest.done)
                installRequest.done(false);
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
        connect(reply, &QNetworkReply::finished, this, [this, reply, transfer, read, installRequest] {
            reply->deleteLater();
            if (reply->error() == QNetworkReply::NoError)
                read();
            downloadReply_ = nullptr;
            progress_->hide();
            updateDownloadActions();
            bool good = false;
            if (!transfer->error.isEmpty()) {
                statusBar()->showMessage(transfer->error);
            } else if (reply->error() != QNetworkReply::NoError) {
                statusBar()->showMessage(reply->error() == QNetworkReply::OperationCanceledError ?
                    QStringLiteral("Download canceled.") : reply->errorString());
            } else if (transfer->received != transfer->size || transfer->hash.result() != transfer->checksum) {
                statusBar()->showMessage(QStringLiteral("Download failed size or SHA-256 verification."));
            } else if (!transfer->file.commit()) {
                statusBar()->showMessage(transfer->file.errorString());
            } else if (installRequest.archive) {
                good = true;
                runInstallOperation(installRequest);
            } else {
                statusBar()->showMessage(QStringLiteral("ZIP downloaded and SHA-256 verified."));
            }
            if (!good && installRequest.done)
                installRequest.done(false);
        });
    }

#ifdef Q_OS_ANDROID
    // On Android a game's folder is its user data folder (the mods folder's parent), granted once through the system's
    // folder picker: its tree URI in the game's documents provider.
    static QJniObject androidContext() { return QJniObject(QNativeInterface::QAndroidApplication::context()); }

    bool androidInstalled(const QString &key)
    {
        for (const QString &candidate : gameProfile(key).androidPackages)
            if (QJniObject::callStaticMethod<jboolean>("org/gtmods/manager/GameFolders", "installed",
                    "(Landroid/content/Context;Ljava/lang/String;)Z", androidContext().object(),
                    QJniObject::fromString(candidate).object<jstring>()))
                return true;
        return false;
    }

    // GT4 Revisited's mods play in GT4 SpecII Revisited too. On Android the two are apps of their own with a folder each:
    // a GT4 Revisited mod goes to GT4 Revisited's folder, else, for players with only SpecII, to SpecII's.
    QString gameFolder(const QString &key, bool choose)
    {
        if (key != QStringLiteral("gt4r"))
            return ownGameFolder(key, choose);
        const QString specii = QStringLiteral("specii");
        if (QString folder = ownGameFolder(key, false); !folder.isEmpty())
            return folder;
        if (QString folder = ownGameFolder(specii, false); !folder.isEmpty())
            return folder;
        if (!choose)
            return {};
        return ownGameFolder(!androidInstalled(key) && androidInstalled(specii) ? specii : key, true);
    }

    QString ownGameFolder(const QString &key, bool choose)
    {
        const auto &game = gameProfile(key);
        QSettings settings;
        const QString setting = QStringLiteral("gameFolders/") + key;
        const QString kept = settings.value(setting).toString();
        if (!kept.isEmpty() && QJniObject::callStaticMethod<jboolean>("org/gtmods/manager/GameFolders", "usable",
                "(Landroid/content/Context;Ljava/lang/String;)Z", androidContext().object(),
                QJniObject::fromString(kept).object<jstring>()))
            return kept;
        if (!choose)
            return {};
        QString package;
        for (const QString &candidate : game.androidPackages) {
            if (QJniObject::callStaticMethod<jboolean>("org/gtmods/manager/GameFolders", "installed",
                    "(Landroid/content/Context;Ljava/lang/String;)Z", androidContext().object(),
                    QJniObject::fromString(candidate).object<jstring>())) {
                package = candidate;
                break;
            }
        }
        if (package.isEmpty()) {
            QMessageBox::information(this, game.label, key == QStringLiteral("gt4r") ?
                QStringLiteral("Neither GT4-Revisited nor GT4 SpecII Revisited is installed on this device.") :
                QStringLiteral("%1 is not installed on this device.").arg(game.label));
            return {};
        }
        QMessageBox::information(this, QStringLiteral("Allow access to %1").arg(game.label),
            QStringLiteral("Android asks you to choose the folder GT Mod Manager may change.\n\nOn the next screen, "
                           "open \"%1\" and tap \"Use this folder\", then \"Allow\".").arg(QString(game.label).replace(u'-', u' ')));
        const QJniObject intent = QJniObject::callStaticMethod<jobject>("org/gtmods/manager/GameFolders", "pickIntent",
            "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)Landroid/content/Intent;",
            androidContext().object(), QJniObject::fromString(package).object<jstring>(), QJniObject::fromString(game.androidRoot).object<jstring>());
        QEventLoop wait;
        QString picked;
        QtAndroidPrivate::startActivity(intent, 1, [&](int, int resultCode, const QJniObject &data) {
            if (resultCode == -1 /* RESULT_OK */) {
                picked = QJniObject::callStaticMethod<jstring>("org/gtmods/manager/GameFolders", "keep",
                    "(Landroid/content/Context;Landroid/content/Intent;Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;",
                    androidContext().object(), data.object(), QJniObject::fromString(package).object<jstring>(),
                    QJniObject::fromString(game.androidRoot).object<jstring>()).toString();
                if (picked.isEmpty())
                    QMetaObject::invokeMethod(this, [this, game] {
                        QMessageBox::warning(this, game.label, QStringLiteral("That is not the %1 folder. Choose \"%1\" "
                            "itself, not a folder inside it.").arg(QString(game.label).replace(u'-', u' ')));
                    }, Qt::QueuedConnection);
            }
            QMetaObject::invokeMethod(&wait, &QEventLoop::quit, Qt::QueuedConnection);
        });
        wait.exec();
        if (!picked.isEmpty())
            settings.setValue(setting, picked);
        return picked;
    }

    void changeGameFolder(const QString &key)
    {
        QSettings settings;
        const QString setting = QStringLiteral("gameFolders/") + key;
        const QString old = settings.value(setting).toString();
        settings.remove(setting);
        const QString picked = ownGameFolder(key, true);
        if (picked.isEmpty() && !old.isEmpty())
            settings.setValue(setting, old);
        if (!picked.isEmpty())
            statusBar()->showMessage(QStringLiteral("%1 mods folder changed.").arg(gameProfile(key).label));
        if (installedOnly_)
            loadCatalog();
        else
            refreshInstalled();
        findUpdates();
    }

    void openGameFolder(const QString &key)
    {
        const QString tree = ownGameFolder(key, true);
        if (!tree.isEmpty() && !QJniObject::callStaticMethod<jboolean>("org/gtmods/manager/GameFolders", "view",
                "(Landroid/app/Activity;Ljava/lang/String;Ljava/lang/String;)Z",
                QNativeInterface::QAndroidApplication::context().object(), QJniObject::fromString(tree).object<jstring>(),
                QJniObject::fromString(QStringLiteral("mods")).object<jstring>()))
            statusBar()->showMessage(QStringLiteral("No app can show the %1 folder.").arg(gameProfile(key).label));
        if (installedOnly_)
            loadCatalog();
        else
            refreshInstalled();
        findUpdates();
    }
#else
    QString gameFolder(const QString &key, bool choose) { return ownGameFolder(key, choose); }

    QString ownGameFolder(const QString &key, bool choose)
    {
        const auto &game = gameProfile(key);
        QSettings settings;
        const QString setting = QStringLiteral("modsFolders/") + key;
        QString path = settings.value(setting).toString();
        if (!QFileInfo(path).isDir())
            path = game.modsDirectory();
        if (path.isEmpty() && choose) {
            path = QFileDialog::getExistingDirectory(this, QStringLiteral("Choose the %1 mods folder").arg(game.label));
            if (!path.isEmpty())
                settings.setValue(setting, path);
        }
        return path;
    }

    void changeGameFolder(const QString &key)
    {
        const auto &game = gameProfile(key);
        QSettings settings;
        const QString setting = QStringLiteral("modsFolders/") + key;
        const QString current = gameFolder(key, false);
        const QString path = QFileDialog::getExistingDirectory(this, QStringLiteral("Choose the %1 mods folder").arg(game.label),
                                                               current.isEmpty() ? QDir::homePath() : current);
        if (path.isEmpty())
            return;
        // The game's own folder again: forget the choice, so the app follows the game if it moves.
        if (QDir(path) == QDir(game.modsDirectory()))
            settings.remove(setting);
        else
            settings.setValue(setting, path);
        statusBar()->showMessage(QStringLiteral("%1 mods folder: %2").arg(game.label, QDir::toNativeSeparators(path)));
        if (installedOnly_)
            loadCatalog();
        else
            refreshInstalled();
        findUpdates();
    }

    void openGameFolder(const QString &key)
    {
        const QString path = gameFolder(key, true);
        if (!path.isEmpty() && !QDesktopServices::openUrl(QUrl::fromLocalFile(path)))
            statusBar()->showMessage(QStringLiteral("Could not open %1").arg(path));
        if (installedOnly_)
            loadCatalog();
        else
            refreshInstalled();
        findUpdates();
    }
#endif

    AccountPanel *account_ = nullptr;
    QUrl origin_;
    QNetworkAccessManager network_;
    InstallerClient installer_;
    int installationRequest_ = 0;
    int localCatalogRequest_ = 0;
    bool installedOnly_ = false;
    bool installerBusy_ = false;
    bool checkingInstalled_ = false;
    QStringList installedGames_; // the games the selected mod can be installed for, and its versions in each
    QMap<QString, QString> installedVersions_;
    QMap<QString, QString> previousVersions_;
    QNetworkReply *catalogReply_ = nullptr;
    QNetworkReply *downloadReply_ = nullptr;
    QNetworkReply *detailsReply_ = nullptr;
    QNetworkReply *screenshotReply_ = nullptr;
    QNetworkReply *latestReply_ = nullptr;
    QHash<QString, LatestMod> latest_; // the site's mods by installer key
    QList<CatalogEntry> updates_;      // the installed ones with a newer version
    int updatesRequest_ = 0;
    bool updating_ = false; // Update all is at work
    QPushButton *updateNotice_ = nullptr;
    QPushButton *updateAll_ = nullptr;
    QWidget *sharedGt4_ = nullptr;
    QComboBox *sharedChoice_ = nullptr;
    QList<CatalogEntry> entries_;
    QByteArray next_;
    QList<CatalogEntry> releases_;
    QString description_;
    QListWidget *game_;
    QStackedWidget *pages_ = nullptr;
    QComboBox *phoneCategory_ = nullptr;
    QListWidget *category_;
    QList<FilterGroup> filterGroups_, ttGroups_;
    QString catalogCategory_, catalogCollection_, catalogMake_;
    QLineEdit *search_;
    QListWidget *list_;
    QLabel *viewTitle_;
    QLabel *listTitle_;
    QPushButton *validate_ = nullptr;
    QPushButton *discoverTab_;
    QPushButton *installedTab_;
    QPushButton *discsTab_;
    QPushButton *moreTab_;
    QPushButton *hybridTab_ = nullptr;
    QPushButton *iniTab_ = nullptr;
    HybridPage *hybrid_ = nullptr;
    IniEditorPage *iniEditor_ = nullptr;
    QHash<QString, QList<CarSpec>> carSpecs_; // by disc image
    QHash<QString, QList<CarServices::SpecsDone>> specsWaiting_;
    QStackedWidget *sections_;
    AccountPanel::Stats stats_;
    QLabel *title_;
    QLabel *meta_;
    QWidget *pictures_;
    QLabel *screenshot_;
    QLabel *pictureCount_;
    QPushButton *previousPicture_;
    QPushButton *nextPicture_;
    static constexpr int pictureButtonWidth = 40;
    qint64 pictureRelease_ = 0; // whose pictures are shown, how many there are and which one it is
    int pictureTotal_ = 0;
    int picture_ = 0;
    QHash<int, QPixmap> loadedPictures_;
    QPlainTextEdit *details_;
    QComboBox *versions_;
    QPushButton *more_;
    QPushButton *fetch_;
    QPushButton *cancel_;
    QPushButton *install_;
    QPushButton *rollback_;
    QPushButton *uninstall_;
    QPushButton *rename_;
    QPushButton *installGt3_;
    QPushButton *uninstallGt3_;
    QString gt3InstalledVersion_;
    quint64 gt3Request_ = 0;
    QLabel *installedStatus_;
    QProgressBar *progress_;
};
}

std::unique_ptr<QMainWindow> createMainWindow(const QUrl &origin)
{
    return std::make_unique<MainWindow>(origin);
}
