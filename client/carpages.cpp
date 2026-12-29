#include "carpages.h"
#include "gameprofiles.h"

#include <QAbstractItemView>
#include <QApplication>
#include <QCheckBox>
#include <QColorDialog>
#include <QComboBox>
#include <QCompleter>
#include <QCryptographicHash>
#include <QDesktopServices>
#include <QDialog>
#include <QDialogButtonBox>
#include <QDir>
#include <QEventLoop>
#include <QEvent>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QFormLayout>
#include <QFrame>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QKeySequence>
#include <QLabel>
#include <QLineEdit>
#include <QLineF>
#include <QMessageBox>
#include <QMouseEvent>
#include <QPainter>
#include <QPainterPath>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPolygonF>
#include <QPushButton>
#include <QSaveFile>
#include <QScrollArea>
#include <QScrollBar>
#include <QSet>
#include <QSettings>
#include <QSignalBlocker>
#include <QSpinBox>
#include <QStandardPaths>
#include <QStringDecoder>
#include <QTabWidget>
#include <QTemporaryDir>
#include <QTemporaryFile>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>

#include <algorithm>
#include <cmath>
#include <memory>
#include <optional>
#include <tuple>
#include <utility>

using namespace Qt::StringLiterals;

namespace {
constexpr qint64 carFileLimit = 4 * 1024 * 1024;
const QString hybridMark = u"; hybrid made with GT Mod Manager"_s;

QLabel *text(const QString &words, const char *style, QWidget *parent)
{
    auto *item = new QLabel(words, parent);
    item->setObjectName(QString::fromLatin1(style));
    item->setTextFormat(Qt::PlainText);
    item->setWordWrap(true);
    return item;
}

// Scrolling a page must not change the drop-downs and numbers that pass under the pointer.
class WheelGuard : public QObject {
public:
    using QObject::QObject;
    bool eventFilter(QObject *object, QEvent *event) override
    {
        auto *widget = qobject_cast<QWidget *>(object);
        if (event->type() == QEvent::Wheel && widget && !widget->hasFocus()) {
            event->ignore();
            return true;
        }
        return QObject::eventFilter(object, event);
    }
};

void guardWheel(QWidget *widget)
{
    widget->setFocusPolicy(Qt::StrongFocus);
    widget->installEventFilter(new WheelGuard(widget));
}

// A drop-down that finds its items by any part of their text.
QComboBox *searchBox(QWidget *parent, const QString &name)
{
    auto *box = new QComboBox(parent);
    box->setAccessibleName(name);
    box->setEditable(true);
    box->setInsertPolicy(QComboBox::NoInsert);
    box->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    box->setMinimumContentsLength(18);
    box->setMaxVisibleItems(16);
    box->completer()->setCompletionMode(QCompleter::PopupCompletion);
    box->completer()->setFilterMode(Qt::MatchContains);
    box->completer()->setCaseSensitivity(Qt::CaseInsensitive);
    box->completer()->setMaxVisibleItems(14);
    // A window of its own, which the main window's style does not reach.
    box->completer()->popup()->setStyleSheet(
        u"QAbstractItemView { background: #151922; color: #edf0f7; border: 1px solid #344d70; selection-background-color: #233f68; }"_s);
    guardWheel(box);
    // Words that are no item: back to the chosen one.
    QObject::connect(box->lineEdit(), &QLineEdit::editingFinished, box, [box] {
        if (box->completer()->popup() && box->completer()->popup()->isVisible())
            return;
        const int at = box->findText(box->currentText(), Qt::MatchFixedString);
        if (at >= 0)
            box->setCurrentIndex(at);
        box->setEditText(box->itemText(box->currentIndex()));
        box->lineEdit()->setCursorPosition(0);
    });
    QObject::connect(box, &QComboBox::currentIndexChanged, box, [box] { box->lineEdit()->setCursorPosition(0); });
    return box;
}

QComboBox *gameBox(QWidget *parent)
{
    auto *box = new QComboBox(parent);
    box->setAccessibleName(u"Game"_s);
    for (const QString &key : discGameKeys()) // GT4 SpecII Revisited makes cars as GT4 Revisited does, from its own disc
        box->addItem(gameProfile(key).label, key);
    return box;
}

std::optional<QString> readText(const QString &path)
{
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly) || file.size() > carFileLimit)
        return std::nullopt;
    QStringDecoder decode(QStringDecoder::Utf8);
    const QString words = decode(file.readAll());
    return decode.hasError() ? std::nullopt : std::optional<QString>(words);
}

bool writeFile(const QString &path, const QByteArray &data, QString *error)
{
    QSaveFile file(path);
    if (QDir().mkpath(QFileInfo(path).absolutePath()) && file.open(QIODevice::WriteOnly) && file.write(data) == data.size() && file.commit())
        return true;
    *error = u"Could not write %1: %2"_s.arg(QDir::toNativeSeparators(path), file.errorString());
    return false;
}

// A car file of a mod in the mods folder.
struct ModCar {
    QString mod, modName, path;
    CarFile file;
    QString title() const
    {
        const CarSpec car{file.value(u"car"_s, u"label"_s), file.value(u"car"_s, u"name"_s), file.value(u"car"_s, u"maker"_s),
            file.value(u"car"_s, u"year"_s).toInt(), {}};
        return (car.title().isEmpty() ? QFileInfo(path).completeBaseName() : car.title()) + u" — "_s + modName;
    }
};

QList<ModCar> scanCars(const QString &mods)
{
    QList<ModCar> cars;
    if (mods.isEmpty())
        return cars;
    for (const QString &mod : QDir(mods).entryList(QDir::Dirs | QDir::NoDotAndDotDot, QDir::Name)) {
        const QDir folder(mods + u'/' + mod);
        const QDir files(folder.filePath(u"cars"_s));
        const QStringList names = files.entryList({u"*.ini"_s}, QDir::Files, QDir::Name);
        if (names.isEmpty())
            continue;
        QString modName = CarFile(readText(folder.filePath(u"mod.ini"_s)).value_or(QString())).value(u"mod"_s, u"name"_s);
        if (modName.isEmpty())
            modName = mod;
        for (const QString &name : names)
            if (const auto words = readText(files.filePath(name)))
                cars.append({mod, modName, files.filePath(name), CarFile(*words)});
    }
    return cars;
}

const CarSpec *findCar(const QList<CarSpec> &cars, const QString &label)
{
    for (const CarSpec &car : cars)
        if (car.label == label)
            return &car;
    return nullptr;
}

QString partText(const CarSpec &car, CarPart part)
{
    const auto v = [&car](const QString &key) { return car.value(key); };
    switch (part) {
    case CarPart::Engine: return car.engineText();
    case CarPart::Sound: return u"sound %1 · %2"_s.arg(v(u"powertrain.sound_id"_s), car.engineText());
    case CarPart::Drive:
        return v(u"drivetrain.drive"_s) + (v(u"drivetrain.front_torque_pct"_s).isEmpty() ? QString() :
            u", %1% front"_s.arg(v(u"drivetrain.front_torque_pct"_s)));
    case CarPart::Gearbox:
        return u"%1-speed, final drive %2"_s.arg(v(u"drivetrain.gears"_s).split(u' ', Qt::SkipEmptyParts).size()).arg(
            v(u"drivetrain.final_drive"_s).isEmpty() ? u"the base car's"_s : v(u"drivetrain.final_drive"_s));
    case CarPart::Tires: return v(u"tires.front"_s) + u" / "_s + v(u"tires.rear"_s);
    case CarPart::Body: return v(u"body.weight_kg"_s) + u" kg"_s;
    }
    return {};
}

// Fills a drop-down with the cars that have a part; the item data is the car's place in `cars`.
void fillPart(QComboBox *box, const QStringList &first, const QList<CarSpec> &cars, CarPart part)
{
    const QSignalBlocker block(box);
    const QString before = box->currentText(); // the choice stays where the new list still has it
    box->clear();
    for (const QString &item : first)
        box->addItem(item, -1);
    QSet<QString> used;
    for (int i = 0; i < cars.size(); ++i) {
        if (!hasPart(cars[i], part))
            continue;
        QString item = cars[i].title() + u" — "_s + partText(cars[i], part);
        if (used.contains(item))
            item += u" ["_s + cars[i].label + u']';
        used.insert(item);
        box->addItem(item, i);
    }
    box->setCurrentIndex(std::max(0, box->findText(before)));
}

QScrollArea *scroller(QWidget *parent, QWidget *&inside)
{
    auto *scroll = new QScrollArea(parent);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setStyleSheet(u"QScrollArea { background: #101218; border: 0; }"_s);
    inside = new QWidget(scroll);
    inside->setObjectName(u"workspace"_s);
    scroll->setWidget(inside);
    return scroll;
}

QFrame *panel(QWidget *parent, const QString &title, QVBoxLayout *&box)
{
    auto *frame = new QFrame(parent);
    frame->setObjectName(u"panel"_s);
    box = new QVBoxLayout(frame);
    box->setContentsMargins(14, 12, 14, 14);
    box->setSpacing(8);
    if (!title.isEmpty())
        box->addWidget(text(title, "sectionTitle", frame));
    return frame;
}

void message(QWidget *parent, const QString &title, const QString &words)
{
    QMessageBox box(QMessageBox::Warning, title, words, QMessageBox::Ok, parent);
    box.setTextFormat(Qt::PlainText);
    box.exec();
}

bool ask(QWidget *parent, const QString &title, const QString &words, const QString &yes)
{
    QMessageBox box(QMessageBox::Question, title, words, QMessageBox::Cancel, parent);
    box.setTextFormat(Qt::PlainText);
    auto *go = box.addButton(yes, QMessageBox::AcceptRole);
    box.setDefaultButton(QMessageBox::Cancel);
    box.exec();
    return box.clickedButton() == go;
}

QString restartHint(const CarServices &services, const QString &game)
{
    return services.gameRunning(game) ? u" Restart %1 to see it."_s.arg(gameProfile(game).label) : QString();
}

// GT3 shows an empty thumbnail and dealer page for a mod car without pictures, so a car made here gets the original's
// (GT4 shows its donor's by itself). `car`: as CarServices::pictures. Waits for the converter.
struct CarPictures {
    QByteArray picture, thumb;
};
CarPictures carPictures(const CarServices &services, const QString &car)
{
    QTemporaryDir folder;
    if (!services.pictures || !folder.isValid())
        return {};
    auto waiting = std::make_shared<bool>(true);
    QEventLoop loop;
    QPointer<QEventLoop> guard(&loop);
    QApplication::setOverrideCursor(Qt::WaitCursor);
    services.pictures(car, folder.path(), u"car"_s, [waiting, guard](const QString &) {
        *waiting = false;
        if (guard)
            guard->quit();
    });
    QTimer::singleShot(60000, &loop, &QEventLoop::quit);
    if (*waiting)
        loop.exec(QEventLoop::ExcludeUserInputEvents);
    QApplication::restoreOverrideCursor();
    const auto read = [&folder](const QString &name) {
        QFile file(folder.filePath(name));
        return file.open(QIODevice::ReadOnly) ? file.readAll() : QByteArray();
    };
    return {read(u"car.png"_s), read(u"car_thumb.png"_s)};
}

// Writes them beside the car file and names them in it; false (with the error) when a file could not be written.
bool addPictures(CarFile &file, const CarPictures &pictures, const QString &mod, const QString &id, QString *error)
{
    for (const auto &[key, data, tail] : {std::tuple{u"picture"_s, pictures.picture, u".png"_s}, std::tuple{u"thumb"_s, pictures.thumb, u"_thumb.png"_s}}) {
        if (data.isEmpty())
            continue;
        const QString path = u"images/"_s + id + tail;
        if (!writeFile(mod + u'/' + path, data, error))
            return false;
        file.set(u"dealer"_s, key, path);
    }
    return true;
}

// The torque curve (blue) with its power (orange). Points drag; a double click adds one, a right click removes one.
class CurveView : public QWidget {
public:
    CurveView(int mostPoints, QWidget *parent) : QWidget(parent), most_(mostPoints)
    {
        setMinimumHeight(190);
        setMouseTracking(true);
        setToolTip(u"Drag a point to move it. Double-click to add one, right-click to remove one."_s);
        setAccessibleName(u"Torque curve graph"_s);
    }
    void setCurve(const QList<QPair<double, double>> &curve, bool own)
    {
        curve_ = curve;
        own_ = own;
        update();
    }
    std::function<void(const QList<QPair<double, double>> &)> changed;

protected:
    void paintEvent(QPaintEvent *) override
    {
        QPainter p(this);
        p.setRenderHint(QPainter::Antialiasing);
        p.fillRect(rect(), QColor(0x11, 0x16, 0x20));
        if (grabbed_ < 0)
            scale();
        const QRectF area = plot();
        p.setPen(QColor(0x2b, 0x31, 0x40));
        for (int i = 0; i <= 4; ++i) {
            const double y = area.top() + area.height() * i / 4;
            p.drawLine(QPointF(area.left(), y), QPointF(area.right(), y));
        }
        p.setPen(QColor(0xa5, 0xaf, 0xc1));
        QFont small = font();
        small.setPointSizeF(std::max(7.0, small.pointSizeF() * 0.85));
        p.setFont(small);
        for (int rpm = 0; rpm <= int(maxRpm_); rpm += maxRpm_ > 12000 ? 4000 : 2000)
            p.drawText(QRectF(area.left() + area.width() * rpm / maxRpm_ - 30, area.bottom() + 3, 60, 16), Qt::AlignCenter, QString::number(rpm));
        for (int i = 0; i <= 4; i += 2)
            p.drawText(QRectF(0, area.top() + area.height() * i / 4 - 8, area.left() - 6, 16), Qt::AlignRight | Qt::AlignVCenter,
                QString::number(std::lround(maxNm_ * (4 - i) / 4)));
        if (curve_.isEmpty()) {
            p.drawText(area, Qt::AlignCenter, u"No torque curve: the donor's is used"_s);
            return;
        }
        double peakPs = 0, peakNm = 0;
        for (const auto &[rpm, nm] : curve_)
            peakPs = std::max(peakPs, nm * rpm / 9549.3 * 1.35962), peakNm = std::max(peakNm, nm);
        QPolygonF torque, power;
        for (const auto &[rpm, nm] : curve_) {
            torque << at(rpm, nm);
            power << QPointF(at(rpm, 0).x(), area.bottom() - area.height() * (nm * rpm / 9549.3 * 1.35962) / std::max(1.0, peakPs * 1.12));
        }
        p.setPen(QPen(QColor(0xe0, 0x8a, 0x3c), 1.5, own_ ? Qt::SolidLine : Qt::DashLine));
        p.drawPolyline(power);
        p.setPen(QPen(QColor(0x5d, 0x96, 0xff), 2, own_ ? Qt::SolidLine : Qt::DashLine));
        p.drawPolyline(torque);
        p.setBrush(QColor(0x5d, 0x96, 0xff));
        for (const QPointF &point : torque)
            p.drawEllipse(point, 4, 4);
        p.setPen(QColor(0xed, 0xf0, 0xf7));
        p.drawText(QRectF(area.left() + 8, 2, area.width() - 8, 16), Qt::AlignLeft | Qt::AlignVCenter,
            u"Torque %1 Nm (blue)   Power %2 PS (orange)%3"_s.arg(std::lround(peakNm)).arg(std::lround(peakPs)).arg(own_ ? QString() : u"   donor's"_s));
    }
    void mousePressEvent(QMouseEvent *event) override
    {
        const int at = nearest(event->position());
        if (event->button() == Qt::RightButton && at >= 0 && curve_.size() > 2) {
            curve_.removeAt(at);
            commit();
        } else if (event->button() == Qt::LeftButton) {
            grabbed_ = at;
        }
    }
    void mouseMoveEvent(QMouseEvent *event) override
    {
        if (grabbed_ < 0) {
            setCursor(nearest(event->position()) >= 0 ? Qt::OpenHandCursor : Qt::ArrowCursor);
            return;
        }
        auto [rpm, nm] = value(event->position());
        // A point stays between its neighbors.
        const double low = grabbed_ > 0 ? curve_[grabbed_ - 1].first + 100 : 0;
        const double high = grabbed_ + 1 < curve_.size() ? curve_[grabbed_ + 1].first - 100 : 25500;
        curve_[grabbed_] = {std::max(low, std::min(high, rpm)), nm};
        moved_ = true;
        update();
    }
    void mouseReleaseEvent(QMouseEvent *) override
    {
        const bool moved = moved_;
        grabbed_ = -1;
        moved_ = false;
        if (moved)
            commit();
    }
    void mouseDoubleClickEvent(QMouseEvent *event) override
    {
        const auto point = value(event->position());
        if (event->button() != Qt::LeftButton || curve_.size() >= most_)
            return;
        for (const auto &other : curve_)
            if (std::abs(other.first - point.first) < 100)
                return;
        curve_.append(point);
        std::sort(curve_.begin(), curve_.end());
        commit();
    }

private:
    QRectF plot() const { return QRectF(46, 22, width() - 62, height() - 46); }
    void scale()
    {
        maxRpm_ = 8000, maxNm_ = 100;
        for (const auto &[rpm, nm] : curve_)
            maxRpm_ = std::max(maxRpm_, rpm + 500), maxNm_ = std::max(maxNm_, nm * 1.15);
    }
    QPointF at(double rpm, double nm) const
    {
        const QRectF a = plot();
        return {a.left() + a.width() * rpm / maxRpm_, a.bottom() - a.height() * nm / maxNm_};
    }
    QPair<double, double> value(const QPointF &p) const
    {
        const QRectF a = plot();
        return {std::clamp(std::round((p.x() - a.left()) / a.width() * maxRpm_ / 100) * 100, 0.0, 25500.0),
            std::clamp(std::round((a.bottom() - p.y()) / a.height() * maxNm_), 0.0, 6400.0)};
    }
    int nearest(const QPointF &p) const
    {
        int best = -1;
        double distance = 12;
        for (int i = 0; i < curve_.size(); ++i)
            if (const double d = QLineF(at(curve_[i].first, curve_[i].second), p).length(); d < distance)
                distance = d, best = i;
        return best;
    }
    void commit()
    {
        own_ = true;
        update();
        if (changed)
            changed(curve_);
    }
    QList<QPair<double, double>> curve_;
    int most_, grabbed_ = -1;
    bool own_ = true, moved_ = false;
    double maxRpm_ = 8000, maxNm_ = 100;
};
}

// ---- Hybrid ----

struct HybridPage::Private {
    struct Base {
        CarSpec car;
        int mod = -1; // in modCars; -1: a disc car
    };
    HybridPage *q;
    CarServices services;
    QComboBox *game, *base, *dealer, *engine, *sound, *drive, *gearbox, *tires;
    QSpinBox *power, *weight;
    QLineEdit *name, *label;
    QLabel *summary, *notice, *dealerCaption, *made;
    QPushButton *disc, *create, *edit;
    QPlainTextEdit *preview;
    QWidget *controls;
    QList<CarSpec> discCars, donors;
    QList<ModCar> modCars;
    QList<Base> bases;
    QString lastPath, dealerFor;
    bool labelTyped = false, nameTyped = false;
    int request = 0;

    QString key() const { return game->currentData().toString(); }
    const Base *chosen() const
    {
        const int at = base->currentIndex() < 0 ? -1 : base->currentData().toInt();
        return at >= 0 && at < bases.size() ? &bases[at] : nullptr;
    }
    const CarSpec *part(const QComboBox *box) const
    {
        const int at = box->currentIndex() < 0 ? -1 : box->currentData().toInt();
        return at >= 0 && at < donors.size() ? &donors[at] : nullptr;
    }

    void load(bool choose)
    {
        const int mine = ++request;
        modCars = scanCars(services.modsFolder(key(), choose));
        notice->setText(u"Reading the cars of your disc…"_s);
        notice->show();
        disc->hide();
        controls->setEnabled(false);
        services.specs(key(), choose, [this, mine, self = QPointer<HybridPage>(q)](const QList<CarSpec> &cars, const QString &error) {
            if (!self || mine != request)
                return;
            discCars = cars;
            const bool ready = !cars.isEmpty();
            notice->setText(ready ? QString() : error.isEmpty() ?
                u"Hybrids use the engines, sounds and drivetrains on your own %1 disc. Choose its image to begin."_s.arg(
                    key() == u"gt3r"_s ? u"Gran Turismo 3"_s : u"Gran Turismo 4"_s) : error);
            notice->setVisible(!ready);
            disc->setVisible(!ready);
            controls->setEnabled(ready);
            fill();
        });
    }

    void fill()
    {
        const QString before = chosen() ? chosen()->car.label : QString();
        bases.clear();
        donors.clear();
        for (const CarSpec &car : discCars) {
            bases.append({car, -1});
            donors.append(car);
        }
        for (int i = 0; i < modCars.size() && !discCars.isEmpty(); ++i) {
            const CarFile &file = modCars[i].file;
            const CarSpec *donor = findCar(discCars, file.value(u"car"_s, u"donor"_s));
            // Cars the game takes from a records file have no figures here, and would ignore new ones.
            if (!donor || usesRecords(file, key()) || findCar(discCars, file.value(u"car"_s, u"label"_s)))
                continue;
            CarSpec car = resolveCar(file, donor);
            car.name = modCars[i].title();
            car.maker.clear();
            car.year = 0;
            donors.append(car);
            if (car.value(u"powertrain.type"_s).compare("electric"_L1, Qt::CaseInsensitive) != 0)
                bases.append({car, i});
        }
        {
            const QSignalBlocker block(base);
            base->clear();
            QSet<QString> used;
            int at = 0;
            for (int i = 0; i < bases.size(); ++i) {
                QString item = bases[i].car.title();
                if (used.contains(item))
                    item += u" ["_s + bases[i].car.label + u']';
                used.insert(item);
                base->addItem(item, i);
                if (bases[i].car.label == before)
                    at = i;
            }
            if (!bases.isEmpty())
                base->setCurrentIndex(at);
        }
        fillDealers();
        fillPart(engine, {u"Keep the base car's engine"_s}, donors, CarPart::Engine);
        fillPart(sound, {u"Match the engine"_s, u"Keep the base car's sound"_s}, donors, CarPart::Sound);
        const QString drivetrain = drive->currentText();
        fillPart(drive, {u"Keep the base car's drivetrain"_s}, donors, CarPart::Drive);
        // Plain layouts too, for a swap that needs no particular car.
        {
            const QSignalBlocker block(drive);
            int at = 1;
            for (const QString &type : {u"FF"_s, u"FR"_s, u"MR"_s, u"RR"_s, u"AWD"_s})
                drive->insertItem(at++, u"Convert to "_s + type, type);
            drive->setCurrentIndex(std::max(0, drive->findText(drivetrain)));
        }
        fillPart(gearbox, {u"Keep the base car's gearbox"_s}, donors, CarPart::Gearbox);
        fillPart(tires, {u"Keep the base car's tires"_s}, donors, CarPart::Tires);
        baseChanged();
    }

    // GT3 sells a car at its maker's dealer, and some makers (tuners, the cars without one) have none. In GT4 a mod car
    // keeps its donor's.
    void fillDealers()
    {
        const bool gt3 = key() == u"gt3r"_s;
        dealer->setVisible(gt3);
        dealerCaption->setVisible(gt3);
        const QSignalBlocker block(dealer);
        const QString before = dealer->currentData().toString();
        dealer->clear();
        dealer->addItem(u"Choose a dealer…"_s, QString());
        QStringList makers;
        const auto add = [&makers](const QString &maker) {
            if (!maker.isEmpty() && maker != u"-"_s && !makers.contains(maker, Qt::CaseInsensitive))
                makers.append(maker);
        };
        for (const CarSpec &car : std::as_const(discCars))
            if (!car.value(u"car.dealer"_s).isEmpty())
                add(car.maker);
        if (makers.isEmpty()) // (a disc whose dealers could not be read)
            for (const CarSpec &car : std::as_const(discCars))
                add(car.maker);
        const QDir mods(services.modsFolder(key(), false));
        if (gt3 && !services.modsFolder(key(), false).isEmpty())
            for (const QString &mod : mods.entryList(QDir::Dirs | QDir::NoDotAndDotDot)) {
                const QDir brands(mods.filePath(mod + u"/makers"_s));
                for (const QString &brand : brands.entryList({u"*.ini"_s}, QDir::Files))
                    add(CarFile(readText(brands.filePath(brand)).value_or(QString())).value(u"maker"_s, u"name"_s));
            }
        makers.sort(Qt::CaseInsensitive);
        for (const QString &maker : std::as_const(makers))
            dealer->addItem(maker, maker);
        dealer->setCurrentIndex(std::max(0, dealer->findData(before)));
    }

    void baseChanged()
    {
        made->hide();
        if (const Base *b = chosen(); b && dealerFor != key() + b->car.label) {
            dealerFor = key() + b->car.label;
            QString maker = b->car.maker;
            if (b->mod >= 0) {
                const CarFile &file = modCars[b->mod].file;
                maker = file.value(u"car"_s, u"maker"_s);
                if (const CarSpec *donor = findCar(discCars, file.value(u"car"_s, u"donor"_s)); maker.isEmpty() && donor)
                    maker = donor->maker;
            }
            const QSignalBlocker block(dealer);
            dealer->setCurrentIndex(maker.isEmpty() ? 0 : std::max(0, dealer->findText(maker, Qt::MatchFixedString)));
        }
        if (const Base *b = chosen(); b && !nameTyped) {
            const QString own = b->mod < 0 ? b->car.name : modCars[b->mod].file.value(u"car"_s, u"name"_s);
            name->setText(own + u" Hybrid"_s);
            if (!labelTyped)
                label->setText(freeLabel(labelFrom(b->car.label.left(32) + u"_hybrid"_s)));
        } else if (!b) {
            name->clear();
            label->clear();
            nameTyped = labelTyped = false;
        }
        refresh();
    }

    QString folder(const QString &of) const { return services.modsFolder(key(), false) + u"/hybrid_"_s + of; }
    static bool isHybrid(const QString &folder)
    {
        return readText(folder + u"/mod.ini"_s).value_or(QString()).startsWith(hybridMark);
    }
    bool taken(const QString &of, bool hybridToo) const
    {
        if (findCar(discCars, of) || (hybridToo && QFileInfo::exists(folder(of))))
            return true;
        for (const ModCar &car : modCars)
            if (car.file.value(u"car"_s, u"label"_s) == of && car.mod != u"hybrid_"_s + of)
                return true;
        return false;
    }
    QString freeLabel(const QString &wanted) const
    {
        QString out = wanted;
        for (int n = 2; taken(out, true) && n < 1000; ++n) {
            const QString tail = u'_' + QString::number(n);
            out = wanted.left(40 - tail.size()) + tail;
        }
        return out;
    }

    CarFile build() const
    {
        const Base *b = chosen();
        if (!b)
            return {};
        CarFile file;
        const QString car = u"car"_s;
        if (b->mod < 0) {
            file = CarFile(u"; A hybrid of %1, made with GT Mod Manager.\n; What this file leaves out comes from its donor car.\n\n[car]\n"_s.arg(oneLine(b->car.title())));
            file.set(car, u"label"_s, label->text());
            file.set(car, u"name"_s, name->text());
            file.set(car, u"maker"_s, b->car.maker); // (GT4: the donor's)
            if (b->car.year > 0)
                file.set(car, u"year"_s, QString::number(b->car.year));
            file.set(car, u"price"_s, b->car.value(u"car.price"_s));
            file.set(car, u"category"_s, b->car.value(u"car.category"_s));
            file.set(car, u"donor"_s, b->car.label);
            file.set(car, u"fit_body"_s, u"no"_s);
        } else {
            file = modCars[b->mod].file;
            file.set(car, u"label"_s, label->text());
            file.set(car, u"name"_s, name->text());
            file.remove(car, u"records"_s);
            file.removeSection(u"reference"_s);
        }
        const CarSpec *e = part(engine);
        if (e)
            applyPart(file, CarPart::Engine, *e);
        scaleEngine(file, e ? *e : b->car, power->value() / 100.0);
        scaleWeight(file, b->car, weight->value() / 100.0);
        const CarSpec *s = part(sound);
        if (!s && sound->currentIndex() == 0)
            s = e;
        if (s && hasPart(*s, CarPart::Sound))
            applyPart(file, CarPart::Sound, *s);
        if (drive->currentData().typeId() == QMetaType::QString) {
            CarSpec plain;
            plain.values.insert(u"drivetrain.drive"_s, drive->currentData().toString());
            applyPart(file, CarPart::Drive, plain);
        } else if (const CarSpec *from = part(drive)) {
            applyPart(file, CarPart::Drive, *from);
        }
        if (const CarSpec *from = part(gearbox))
            applyPart(file, CarPart::Gearbox, *from);
        if (const CarSpec *from = part(tires))
            applyPart(file, CarPart::Tires, *from);
        if (const QString maker = dealer->currentData().toString(); key() == u"gt3r"_s && !maker.isEmpty())
            file.set(car, u"maker"_s, maker);
        file.set(u"dealer"_s, u"for_sale"_s, u"yes"_s);
        return file;
    }

    void refresh()
    {
        const Base *b = chosen();
        const CarFile file = build();
        preview->setPlainText(b ? file.text() : QString());
        create->setEnabled(b != nullptr);
        if (!b) {
            summary->clear();
            return;
        }
        const auto line = [](const CarSpec &car) {
            const double ps = peakPower(car.value(u"powertrain.curve"_s), car.value(u"powertrain.output_pct"_s).toDouble());
            const double kg = car.value(u"body.weight_kg"_s).toDouble();
            return u"%1 · %2 · %3 kg%4"_s.arg(car.engineText(), car.value(u"drivetrain.drive"_s), QString::number(std::lround(kg)),
                ps > 0 && kg > 0 ? u" · %1 kg/PS"_s.arg(kg / ps, 0, 'f', 2) : QString());
        };
        const CarSpec *donor = findCar(discCars, file.value(u"car"_s, u"donor"_s));
        summary->setText(u"Base:  %1\nHybrid:  %2"_s.arg(line(b->car), line(resolveCar(file, donor))));
    }

    void make()
    {
        const Base *b = chosen();
        const QString mods = services.modsFolder(key(), true);
        if (!b || mods.isEmpty())
            return;
        CarFile file = build();
        const QString id = label->text(), to = folder(id);
        QStringList problems = carProblems(file, key());
        if (key() == u"gt3r"_s && dealer->currentData().toString().isEmpty())
            problems.append(u"Dealer: choose who sells it. The base car's maker has no dealer in the game."_s);
        if (validLabel(id) && taken(id, false))
            problems.append(u"Label: another car already has \"%1\"."_s.arg(id));
        if (problems.isEmpty() && QFileInfo::exists(to)) {
            if (!isHybrid(to))
                problems.append(u"The mods folder already has a hybrid_%1 that this page did not make."_s.arg(id));
            else if (!ask(q, u"Replace hybrid"_s, u"You already made a hybrid with the label %1. Replace it?"_s.arg(id), u"Replace"_s))
                return;
        }
        // A mod car's own body and pictures come along, so the hybrid stands on its own.
        struct Asset { QString path; QByteArray data; };
        QList<Asset> assets;
        if (b->mod >= 0 && problems.isEmpty()) {
            const QString from = QFileInfo(modCars[b->mod].path).absoluteDir().absoluteFilePath(u".."_s);
            QSet<QString> seen;
            for (const auto &[section, keys] : {qMakePair(u"model"_s, QStringList{u"file"_s, u"menu"_s, u"race"_s, u"day"_s, u"eve"_s, u"night"_s}),
                                                qMakePair(u"dealer"_s, QStringList{u"picture"_s, u"thumb"_s, u"logo"_s})})
                for (const QString &k : keys) {
                    const QString path = file.value(section, k);
                    if (path.isEmpty() || seen.contains(path))
                        continue;
                    seen.insert(path);
                    QFile source(from + u'/' + path);
                    if (!source.open(QIODevice::ReadOnly))
                        problems.append(u"The base car's file %1 is missing."_s.arg(path));
                    else
                        assets.append({path, source.readAll()});
                }
        }
        if (!problems.isEmpty()) {
            message(q, u"Hybrid"_s, problems.join(u'\n'));
            return;
        }
        CarFile mod(hybridMark + u"\n[mod]\n"_s);
        mod.set(u"mod"_s, u"name"_s, u"Hybrid: "_s + name->text());
        mod.set(u"mod"_s, u"version"_s, u"1.0"_s);
        mod.set(u"mod"_s, u"description"_s, u"A hybrid of "_s + b->car.title());
        QString error;
        bool good = true, pictured = true;
        if (key() == u"gt3r"_s && file.value(u"dealer"_s, u"thumb"_s).isEmpty()) {
            // The original's: its own body's when the base is a mod car with one, else the disc car's.
            const QString body = file.value(u"model"_s, u"file"_s);
            CarPictures pictures = carPictures(services, b->mod >= 0 && !body.isEmpty() ?
                QFileInfo(modCars[b->mod].path).absoluteDir().absoluteFilePath(u"../"_s + body) : file.value(u"car"_s, u"donor"_s));
            pictured = !pictures.thumb.isEmpty();
            if (!file.value(u"dealer"_s, u"picture"_s).isEmpty())
                pictures.picture.clear(); // (the base has its own)
            good = addPictures(file, pictures, to, id, &error);
        }
        for (const Asset &asset : assets)
            good = good && writeFile(to + u'/' + asset.path, asset.data, &error);
        // mod.ini last: an unfinished folder is never taken for a mod.
        good = good && writeFile(to + u"/cars/"_s + id + u".ini"_s, file.text().toUtf8(), &error) &&
            writeFile(to + u"/mod.ini"_s, mod.text().toUtf8(), &error);
        if (!good) {
            message(q, u"Hybrid"_s, error);
            return;
        }
        lastPath = to + u"/cars/"_s + id + u".ini"_s;
        edit->setEnabled(true);
        const QString title = name->text();
        const QString original = b->car.title();
        modCars = scanCars(mods);
        {
            // The new car joins the lists; its own name and label stay, so making it again replaces it.
            const bool named = std::exchange(nameTyped, true), labelled = std::exchange(labelTyped, true);
            fill();
            nameTyped = named;
            labelTyped = labelled;
        }
        const QString seller = key() == u"gt3r"_s ? u"the %1 dealer"_s.arg(file.value(u"car"_s, u"maker"_s)) : u"the base car's dealer"_s;
        made->setText(u"Made. Buy \"%1\" at %2.%3\nThe original %4 is still sold with its own power and weight, and a car you already own does not change."_s.arg(
            title, seller, restartHint(services, key()), original));
        if (!pictured)
            made->setText(made->text() + u"\nIts pictures could not be read from the disc, so the game shows none."_s);
        made->show();
        services.status(u"Made %1. It is for sale at %2."_s.arg(title, seller) + restartHint(services, key()));
    }
};

HybridPage::HybridPage(CarServices services, QWidget *parent) : QWidget(parent), d(new Private)
{
    d->q = this;
    d->services = std::move(services);
    setObjectName(u"hybridPage"_s);
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    QWidget *inside = nullptr;
    outer->addWidget(scroller(this, inside));
    auto *column = new QVBoxLayout(inside);
    column->setContentsMargins(20, 20, 20, 14);
    column->setSpacing(12);
    auto *head = new QHBoxLayout();
    head->addWidget(text(u"Hybrid"_s, "pageTitle", inside), 1);
    d->game = gameBox(inside);
    head->addWidget(d->game);
    column->addLayout(head);
    column->addWidget(text(u"Build a new car from any car in the game with the engine, sound and drivetrain of others. The original cars stay as they are."_s, "muted", inside));
    d->notice = text({}, "muted", inside);
    d->notice->hide();
    d->disc = new QPushButton(u"Choose disc image…"_s, inside);
    d->disc->hide();
    column->addWidget(d->notice);
    column->addWidget(d->disc, 0, Qt::AlignLeft);

    d->controls = new QWidget(inside);
    auto *parts = new QVBoxLayout(d->controls);
    parts->setContentsMargins(0, 0, 0, 0);
    parts->setSpacing(12);
    column->addWidget(d->controls);
    QVBoxLayout *box = nullptr;
    const auto row = [this](QGridLayout *grid, const QString &title, QWidget *widget) {
        const int at = grid->rowCount();
        auto *caption = new QLabel(title, d->controls);
        caption->setBuddy(widget);
        grid->addWidget(caption, at, 0);
        grid->addWidget(widget, at, 1);
        grid->setColumnStretch(1, 1);
    };
    parts->addWidget(panel(d->controls, u"Base car"_s, box));
    auto *grid = new QGridLayout();
    box->addLayout(grid);
    d->base = searchBox(d->controls, u"Base car"_s);
    d->name = new QLineEdit(d->controls);
    d->name->setAccessibleName(u"Hybrid name"_s);
    d->label = new QLineEdit(d->controls);
    d->label->setAccessibleName(u"Hybrid label"_s);
    d->label->setMaxLength(40);
    d->label->setToolTip(u"The car's unique id: a-z, 0-9 and _. Garages and saves use it."_s);
    row(grid, u"Car"_s, d->base);
    row(grid, u"New name"_s, d->name);
    row(grid, u"Label"_s, d->label);
    d->dealer = new QComboBox(d->controls);
    d->dealer->setAccessibleName(u"Dealer"_s);
    d->dealer->setToolTip(u"The maker whose dealer sells the hybrid in GT Mode."_s);
    guardWheel(d->dealer);
    row(grid, u"Dealer"_s, d->dealer);
    d->dealerCaption = qobject_cast<QLabel *>(grid->itemAtPosition(grid->rowCount() - 1, 0)->widget());

    parts->addWidget(panel(d->controls, u"Parts from other cars"_s, box));
    box->addWidget(text(u"Type part of a car's name, or an engine such as V12 or TURBO, to search a list."_s, "muted", d->controls));
    grid = new QGridLayout();
    box->addLayout(grid);
    d->engine = searchBox(d->controls, u"Engine donor"_s);
    d->sound = searchBox(d->controls, u"Sound donor"_s);
    d->drive = searchBox(d->controls, u"Drivetrain donor"_s);
    d->gearbox = searchBox(d->controls, u"Gearbox donor"_s);
    d->tires = searchBox(d->controls, u"Tires donor"_s);
    row(grid, u"Engine"_s, d->engine);
    row(grid, u"Engine sound"_s, d->sound);
    row(grid, u"Drivetrain"_s, d->drive);
    row(grid, u"Gearbox"_s, d->gearbox);
    row(grid, u"Tires"_s, d->tires);
    const auto percent = [this](const QString &name, int least, int most) {
        auto *spin = new QSpinBox(d->controls);
        spin->setButtonSymbols(QAbstractSpinBox::NoButtons);
        spin->setAccessibleName(name);
        spin->setRange(least, most);
        spin->setSingleStep(5);
        spin->setValue(100);
        spin->setSuffix(u" %"_s);
        guardWheel(spin);
        return spin;
    };
    d->power = percent(u"Power multiplier"_s, 10, 1000);
    d->weight = percent(u"Weight multiplier"_s, 20, 300);
    row(grid, u"Power"_s, d->power);
    row(grid, u"Weight"_s, d->weight);

    parts->addWidget(panel(d->controls, u"Result"_s, box));
    d->summary = text({}, "muted", d->controls);
    box->addWidget(d->summary);
    d->preview = new QPlainTextEdit(d->controls);
    d->preview->setAccessibleName(u"Hybrid car file"_s);
    d->preview->setReadOnly(true);
    d->preview->setLineWrapMode(QPlainTextEdit::NoWrap);
    d->preview->setMinimumHeight(230);
    box->addWidget(d->preview);
    auto *actions = new QHBoxLayout();
    d->create = new QPushButton(u"Create hybrid"_s, d->controls);
    d->create->setObjectName(u"download"_s);
    d->edit = new QPushButton(u"Edit in INI Editor"_s, d->controls);
    d->edit->setEnabled(false);
    actions->addWidget(d->create);
    actions->addWidget(d->edit);
    actions->addStretch();
    box->addLayout(actions);
    d->made = text({}, "status", d->controls);
    d->made->hide();
    box->addWidget(d->made);
    column->addStretch();

    connect(d->game, &QComboBox::currentIndexChanged, this, [this] {
        d->nameTyped = d->labelTyped = false;
        d->edit->setEnabled(false);
        d->load(false);
    });
    connect(d->disc, &QPushButton::clicked, this, [this] { d->load(true); });
    connect(d->base, &QComboBox::currentIndexChanged, this, [this] { d->baseChanged(); });
    connect(d->dealer, &QComboBox::currentIndexChanged, this, [this] { d->refresh(); });
    for (QComboBox *part : {d->engine, d->sound, d->drive, d->gearbox, d->tires})
        connect(part, &QComboBox::currentIndexChanged, this, [this] { d->refresh(); });
    for (QSpinBox *spin : {d->power, d->weight})
        connect(spin, &QSpinBox::valueChanged, this, [this] { d->refresh(); });
    connect(d->name, &QLineEdit::textEdited, this, [this](const QString &name) {
        d->nameTyped = true;
        if (!d->labelTyped)
            d->label->setText(d->freeLabel(labelFrom(name)));
        d->refresh();
    });
    connect(d->label, &QLineEdit::textEdited, this, [this] { d->labelTyped = true; d->refresh(); });
    connect(d->create, &QPushButton::clicked, this, [this] { d->make(); });
    connect(d->edit, &QPushButton::clicked, this, [this] { d->services.edit(d->key(), d->lastPath); });
}

HybridPage::~HybridPage() = default;

void HybridPage::activate()
{
    // The choices stay while the disc's cars are known; only a first visit (or a missing disc) reads it.
    if (d->discCars.isEmpty())
        d->load(false);
}

// ---- INI Editor ----

struct IniEditorPage::Private {
    IniEditorPage *q;
    CarServices services;
    QComboBox *game, *car;
    QPushButton *fresh, *save, *revert, *original, *folder, *disc;
    QLabel *empty, *state, *problems;
    QTabWidget *tabs;
    QScrollArea *scroll;
    QPlainTextEdit *raw;
    QList<ModCar> cars;
    QList<CarSpec> discCars;
    CarFile file;
    QString path, loaded; // the open car file and its text as read
    bool crlf = false, rebuilding = false;
    int request = 0;

    QString key() const { return game->currentData().toString(); }
    bool dirty() const { return !path.isEmpty() && file.text() != CarFile(loaded).text(); }

    // The first text of every file the app edits is kept, so the mod author's version can come back. A file that was
    // changed by something else since the app saved it (a mod update) starts over.
    QString keptPath() const
    {
        const QString id = QString::fromLatin1(QCryptographicHash::hash(QFileInfo(path).absoluteFilePath().toUtf8(), QCryptographicHash::Sha256).toHex().left(32));
        return QStandardPaths::writableLocation(QStandardPaths::AppDataLocation) + u"/ini-originals/"_s + id;
    }
    static QByteArray digest(const QByteArray &data) { return QCryptographicHash::hash(data, QCryptographicHash::Sha256).toHex(); }
    bool hasOriginal() const
    {
        QFile saved(keptPath() + u".saved"_s);
        return QFileInfo::exists(keptPath() + u".ini"_s) && saved.open(QIODevice::ReadOnly) && saved.readAll() == digest(loaded.toUtf8());
    }

    void list(const QString &open)
    {
        cars = scanCars(services.modsFolder(key(), false));
        std::sort(cars.begin(), cars.end(), [](const ModCar &a, const ModCar &b) { return a.title().compare(b.title(), Qt::CaseInsensitive) < 0; });
        const QSignalBlocker block(car);
        car->clear();
        QSet<QString> used;
        int at = -1;
        for (int i = 0; i < cars.size(); ++i) {
            QString item = cars[i].title();
            if (used.contains(item))
                item += u" ["_s + QFileInfo(cars[i].path).completeBaseName() + u']';
            used.insert(item);
            car->addItem(item, i);
            if (QFileInfo(cars[i].path) == QFileInfo(open))
                at = i;
        }
        car->setCurrentIndex(at);
        if (at < 0)
            car->setEditText({});
        car->lineEdit()->setPlaceholderText(cars.isEmpty() ? u"No car mods found"_s : u"Choose or search a car (%1)"_s.arg(cars.size()));
        car->setEnabled(!cars.isEmpty());
        load(at >= 0 ? cars[at].path : QString());
    }

    void load(const QString &from)
    {
        path.clear();
        loaded.clear();
        file = {};
        if (!from.isEmpty()) {
            if (const auto words = readText(from)) {
                path = from;
                loaded = *words;
                crlf = loaded.contains("\r\n"_L1);
                file = CarFile(loaded);
            } else {
                message(q, u"INI Editor"_s, u"Could not read %1 as a UTF-8 text file."_s.arg(QDir::toNativeSeparators(from)));
            }
        }
        rebuild(false);
        showText();
    }

    void showText()
    {
        const QSignalBlocker block(raw);
        raw->setPlainText(file.text());
    }

    void changed()
    {
        if (path.isEmpty())
            return;
        QStringList warnings;
        const QStringList errors = carProblems(file, key(), &warnings);
        problems->setText((errors + warnings).join(u'\n'));
        problems->setStyleSheet(errors.isEmpty() ? u"color: #e0b34c;"_s : u"color: #ff8c8c;"_s);
        problems->setVisible(!errors.isEmpty() || !warnings.isEmpty());
        state->setText(dirty() ? u"Unsaved changes"_s : QString());
        save->setEnabled(dirty());
        revert->setEnabled(dirty());
        original->setEnabled(hasOriginal());
    }

    void set(const QString &section, const QString &name, const QString &value)
    {
        if (rebuilding || file.value(section, name) == oneLine(value))
            return;
        file.set(section, name, value);
        changed();
    }

    // Builds the form again once the current event is done: it may come from a widget of the old form.
    void rebuildLater()
    {
        QTimer::singleShot(0, q, [this] { rebuild(true); });
    }

    QWidget *editor(const CarField &field, const CarSpec *donor, QWidget *parent)
    {
        const QString value = file.value(field.section, field.key);
        QString lent = donor && field.section != u"car"_s ? donor->value(field.section + u'.' + field.key) : QString();
        const QString section = field.section, name = field.key;
        switch (field.kind) {
        case CarField::YesNo:
        case CarField::Choice: {
            auto *box = new QComboBox(parent);
            guardWheel(box);
            box->addItem(lent.isEmpty() ? u"Not set"_s : u"Donor's (%1)"_s.arg(lent), QString());
            const QStringList choices = field.kind == CarField::YesNo ? QStringList{u"yes"_s, u"no"_s} : field.choices;
            for (const QString &choice : choices)
                box->addItem(choice, choice);
            int at = value.isEmpty() ? 0 : -1;
            for (int i = 1; i < box->count() && at < 0; ++i)
                if (box->itemData(i).toString().compare(value, Qt::CaseInsensitive) == 0)
                    at = i;
            if (at < 0) {
                box->addItem(value, value);
                at = box->count() - 1;
            }
            box->setCurrentIndex(at);
            QObject::connect(box, &QComboBox::currentIndexChanged, q, [this, box, section, name] { set(section, name, box->currentData().toString()); });
            return box;
        }
        case CarField::Donor:
        case CarField::Sound: {
            if (discCars.isEmpty())
                break;
            auto *box = searchBox(parent, field.label);
            const bool sound = field.kind == CarField::Sound;
            box->addItem(sound ? u"Donor's sound"_s : u"Choose a donor car"_s, QString());
            QSet<QString> used;
            int at = value.isEmpty() ? 0 : -1;
            for (const CarSpec &from : std::as_const(discCars)) {
                const QString data = sound ? from.value(u"powertrain.sound_id"_s) : from.label;
                if (sound && !hasPart(from, CarPart::Sound))
                    continue;
                QString item = from.title() + u" — "_s + (sound ? partText(from, CarPart::Sound) : from.engineText());
                if (used.contains(item))
                    item += u" ["_s + from.label + u']';
                used.insert(item);
                box->addItem(item, data);
                if (at < 0 && data == value)
                    at = box->count() - 1;
            }
            if (at < 0) {
                box->addItem(sound ? u"Sound "_s + value : value + u" (not on this disc)"_s, value);
                at = box->count() - 1;
            }
            box->setCurrentIndex(at);
            box->lineEdit()->setCursorPosition(0);
            QObject::connect(box, &QComboBox::currentIndexChanged, q, [this, box, section, name, sound] {
                if (rebuilding || file.value(section, name) == box->currentData().toString())
                    return;
                set(section, name, box->currentData().toString());
                if (!sound)
                    rebuildLater(); // (the figures it lends)
            });
            return box;
        }
        case CarField::Suggest:
        case CarField::Maker: {
            auto *box = new QComboBox(parent);
            guardWheel(box);
            box->setEditable(true);
            box->setInsertPolicy(QComboBox::NoInsert);
            QStringList choices = field.choices;
            const QString from = field.section + u'.' + field.key;
            for (const CarSpec &other : std::as_const(discCars))
                choices.append(field.kind == CarField::Maker ? other.maker : other.value(from));
            if (field.kind == CarField::Maker)
                for (const ModCar &other : std::as_const(cars))
                    choices.append(other.file.value(u"car"_s, u"maker"_s));
            choices.removeAll(QString());
            choices.removeAll(u"-"_s);
            QSet<QString> seen;
            choices.removeIf([&seen](const QString &choice) {
                const bool known = seen.contains(choice.toLower());
                seen.insert(choice.toLower());
                return known;
            });
            choices.sort(Qt::CaseInsensitive);
            box->addItem(QString());
            box->addItems(choices);
            box->setCurrentIndex(box->findText(value)); // the list opens at the value
            box->setEditText(value);
            box->lineEdit()->setPlaceholderText(lent.isEmpty() ? QString() : u"Donor's: "_s + lent);
            QObject::connect(box, &QComboBox::currentTextChanged, q, [this, section, name](const QString &now) { set(section, name, now); });
            return box;
        }
        default:
            break;
        }
        auto *line = new QLineEdit(value, parent);
        line->setCursorPosition(0);
        line->setPlaceholderText(lent.isEmpty() ? QString() : u"Donor's: "_s + lent);
        if (field.key == u"label"_s)
            line->setReadOnly(true);
        QObject::connect(line, &QLineEdit::textEdited, q, [this, section, name](const QString &now) { set(section, name, now); });
        return line;
    }

    void addCurve(QVBoxLayout *box, const CarField &field, const CarSpec *donor, QWidget *parent)
    {
        auto *view = new CurveView(key() == u"gt3r"_s ? 16 : 24, parent);
        auto *line = new QLineEdit(file.value(field.section, field.key), parent);
        line->setAccessibleName(field.label);
        line->setCursorPosition(0);
        line->setPlaceholderText(u"rpm:Nm points, such as 1000:120 2000:150 3000:170"_s);
        const QList<QPair<double, double>> lent = donor ? parseCurve(donor->value(u"powertrain.curve"_s)) : QList<QPair<double, double>>();
        const auto show = [view, lent](const QString &words) {
            const auto own = parseCurve(words);
            view->setCurve(own.isEmpty() ? lent : own, !own.isEmpty());
        };
        show(line->text());
        box->addWidget(view);
        auto *row = new QHBoxLayout();
        auto *caption = new QLabel(field.label, parent);
        caption->setToolTip(field.help);
        row->addWidget(caption);
        row->addWidget(line, 1);
        box->addLayout(row);
        QObject::connect(line, &QLineEdit::textEdited, q, [this, show](const QString &now) {
            set(u"powertrain"_s, u"curve"_s, now);
            show(now);
        });
        view->changed = [this, line](const QList<QPair<double, double>> &curve) {
            line->setText(formatCurve(curve));
            line->setCursorPosition(0);
            set(u"powertrain"_s, u"curve"_s, line->text());
        };
    }

    void addPaints(QVBoxLayout *box, QWidget *parent)
    {
        auto *rows = new QVBoxLayout();
        box->addLayout(rows);
        struct Row { QPointer<QLineEdit> name, color; };
        auto all = std::make_shared<QList<Row>>();
        const auto commit = [this, all] {
            QList<QPair<QString, QString>> paints;
            for (const Row &row : std::as_const(*all))
                if (row.name && !row.name->text().trimmed().isEmpty() && !row.color->text().trimmed().isEmpty())
                    paints.append({oneLine(row.name->text()).remove(u'=').remove(u'['), row.color->text()});
            file.setEntries(u"paints"_s, paints);
            changed();
        };
        const auto add = [this, rows, all, commit, parent](const QString &paint, const QString &color) {
            auto *holder = new QWidget(parent);
            auto *row = new QHBoxLayout(holder);
            row->setContentsMargins(0, 0, 0, 0);
            auto *name = new QLineEdit(paint, holder);
            name->setAccessibleName(u"Paint name"_s);
            auto *hex = new QLineEdit(color, holder);
            hex->setAccessibleName(u"Paint color"_s);
            hex->setMaximumWidth(110);
            auto *pick = new QPushButton(holder);
            pick->setAccessibleName(u"Pick a color"_s);
            pick->setFixedWidth(44);
            auto *drop = new QPushButton(u"Remove"_s, holder);
            const auto swatch = [pick](const QString &value) {
                const QColor c(value.startsWith(u'#') ? value : u'#' + value);
                pick->setStyleSheet(c.isValid() ? u"background: %1;"_s.arg(c.name()) : QString());
            };
            swatch(color);
            row->addWidget(name, 1);
            row->addWidget(hex);
            row->addWidget(pick);
            row->addWidget(drop);
            rows->addWidget(holder);
            all->append(Row{name, hex});
            QObject::connect(name, &QLineEdit::textEdited, q, commit);
            QObject::connect(hex, &QLineEdit::textEdited, q, [swatch, commit](const QString &value) { swatch(value); commit(); });
            QObject::connect(pick, &QPushButton::clicked, q, [this, hex, swatch, commit] {
                const QColor c = QColorDialog::getColor(QColor(hex->text()), q, u"Paint color"_s);
                if (c.isValid()) {
                    hex->setText(c.name().toUpper());
                    swatch(hex->text());
                    commit();
                }
            });
            QObject::connect(drop, &QPushButton::clicked, q, [all, name, holder, commit] {
                all->removeIf([name](const Row &r) { return r.name == name; });
                holder->deleteLater();
                commit();
            });
        };
        for (const auto &[paint, color] : file.entries(u"paints"_s))
            add(paint, color);
        auto *more = new QPushButton(u"Add paint"_s, parent);
        QObject::connect(more, &QPushButton::clicked, q, [add, commit, all] {
            add(u"New paint %1"_s.arg(all->size() + 1), u"#C8102E"_s);
            commit();
        });
        box->addWidget(more, 0, Qt::AlignLeft);
    }

    void rebuild(bool keepPlace)
    {
        const int place = keepPlace ? scroll->verticalScrollBar()->value() : 0;
        rebuilding = true;
        const bool open = !path.isEmpty();
        tabs->setVisible(open);
        empty->setVisible(!open);
        for (QWidget *widget : std::initializer_list<QWidget *>{save, revert, original, folder, state, problems})
            widget->setVisible(open);
        auto *inside = new QWidget(scroll);
        inside->setObjectName(u"workspace"_s);
        auto *column = new QVBoxLayout(inside);
        column->setContentsMargins(0, 10, 8, 10);
        column->setSpacing(12);
        if (open) {
            const CarSpec *donor = findCar(discCars, file.value(u"car"_s, u"donor"_s));
            const bool records = usesRecords(file, key());
            if (records)
                column->addWidget(text(u"This car was exported from a disc. The game takes its engine, drivetrain, body and tires from its records file and ignores "
                    u"those settings here, so they are turned off. To change them, make a hybrid of the disc's own car, or a new car."_s, "muted", inside));
            static const QSet<QString> fixed{u"body"_s, u"powertrain"_s, u"drivetrain"_s, u"tires"_s};
            QStringList sections;
            QHash<QString, QSet<QString>> known;
            for (const CarField &field : carFields(key())) {
                if (!sections.contains(field.section))
                    sections.append(field.section);
                known[field.section].insert(field.key);
            }
            sections.insert(sections.indexOf(u"model"_s) + 1, u"paints"_s);
            for (const QString &section : file.sections())
                if (!sections.contains(section))
                    sections.append(section);
            for (const QString &section : std::as_const(sections)) {
                QVBoxLayout *box = nullptr;
                QFrame *frame = panel(inside, sectionTitle(section), box);
                column->addWidget(frame);
                if (section == u"paints"_s) {
                    addPaints(box, frame);
                    continue;
                }
                if (records && fixed.contains(section))
                    frame->setEnabled(false);
                else if (!discCars.isEmpty())
                    addCopies(box, section, frame);
                auto *grid = new QGridLayout();
                grid->setHorizontalSpacing(12);
                grid->setColumnStretch(1, 1);
                grid->setColumnStretch(3, 1);
                int cell = 0;
                const auto place2 = [&](const QString &title, const QString &unit, const QString &help, QWidget *widget) {
                    auto *caption = new QLabel(unit.isEmpty() ? title : u"%1 (%2)"_s.arg(title, unit), frame);
                    caption->setBuddy(widget);
                    caption->setToolTip(help);
                    widget->setToolTip(help);
                    widget->setAccessibleName(title);
                    grid->addWidget(caption, cell / 2, cell % 2 * 2);
                    grid->addWidget(widget, cell / 2, cell % 2 * 2 + 1);
                    ++cell;
                };
                for (const CarField &field : carFields(key())) {
                    if (field.section != section)
                        continue;
                    if (field.kind == CarField::Curve) {
                        addCurve(box, field, donor, frame);
                        continue;
                    }
                    QWidget *widget = editor(field, donor, frame);
                    if (records && (field.kind == CarField::Donor || field.key == u"fit_body"_s ||
                            (section == u"model"_s && field.key != u"wheel"_s)))
                        widget->setEnabled(false);
                    place2(field.label, field.unit, field.help, widget);
                }
                // Keys without a field of their own (lamps, materials, raw records): as written.
                for (const auto &[name, value] : file.entries(section)) {
                    if (known.value(section).contains(name.toLower()))
                        continue;
                    auto *line = new QLineEdit(value, frame);
                    line->setCursorPosition(0);
                    QObject::connect(line, &QLineEdit::textEdited, q, [this, section = section, name = name](const QString &now) { set(section, name, now); });
                    place2(name, {}, {}, line);
                }
                box->addLayout(grid);
            }
        }
        column->addStretch();
        scroll->setWidget(inside); // (the old form goes)
        rebuilding = false;
        changed();
        QTimer::singleShot(0, q, [this, place] { scroll->verticalScrollBar()->setValue(place); });
    }

    // "Copy from another car" for the sections made of parts.
    void addCopies(QVBoxLayout *box, const QString &section, QWidget *parent)
    {
        QList<QPair<QString, CarPart>> parts;
        if (section == u"powertrain"_s)
            parts = {{u"Copy an engine…"_s, CarPart::Engine}};
        else if (section == u"drivetrain"_s)
            parts = {{u"Copy a drivetrain…"_s, CarPart::Drive}, {u"Copy a gearbox…"_s, CarPart::Gearbox}};
        else if (section == u"tires"_s)
            parts = {{u"Copy tire sizes…"_s, CarPart::Tires}};
        if (parts.isEmpty())
            return;
        auto *row = new QHBoxLayout();
        for (const auto &[title, part] : std::as_const(parts)) {
            auto *from = searchBox(parent, title);
            fillPart(from, {title}, discCars, part);
            from->setToolTip(u"Fills in these settings from a car of the disc."_s);
            row->addWidget(from, 1);
            QObject::connect(from, &QComboBox::currentIndexChanged, q, [this, from, part = part] {
                const int at = from->currentIndex() < 0 ? -1 : from->currentData().toInt();
                if (rebuilding || at < 0 || at >= discCars.size())
                    return;
                applyPart(file, part, discCars[at]);
                rebuildLater();
            });
        }
        box->addLayout(row);
    }

    void readDisc(bool choose)
    {
        const int mine = ++request;
        services.specs(key(), choose, [this, mine, self = QPointer<IniEditorPage>(q)](const QList<CarSpec> &found, const QString &error) {
            if (!self || mine != request)
                return;
            const bool news = found.size() != discCars.size() || (!found.isEmpty() && found[0].label != discCars[0].label);
            discCars = found;
            disc->setVisible(found.isEmpty());
            if (!error.isEmpty())
                services.status(error);
            if (news)
                rebuild(true);
        });
    }

    void store()
    {
        if (!dirty())
            return;
        const QStringList errors = carProblems(file, key());
        if (!errors.isEmpty() && !ask(q, u"Save car file"_s, u"The game will not read this car correctly:\n\n%1"_s.arg(errors.join(u'\n')), u"Save anyway"_s))
            return;
        const auto now = readText(path);
        if (!now || *now != loaded) {
            if (!ask(q, u"Save car file"_s, u"The file changed on disk since you opened it. Replace it with your version?"_s, u"Replace"_s))
                return;
        }
        // The version before the app's first edit.
        QString error;
        const QString kept = keptPath();
        if (!hasOriginal() && !writeFile(kept + u".ini"_s, now.value_or(loaded).toUtf8(), &error)) {
            message(q, u"Save car file"_s, error);
            return;
        }
        const QString words = file.text(), target = path, forGame = key();
        auto source = std::make_shared<QTemporaryFile>();
        if (!source->open() || source->write(words.toUtf8()) != words.toUtf8().size() || !source->flush()) {
            message(q, u"Save car file"_s, u"Could not write a temporary file: "_s + source->errorString());
            return;
        }
        save->setEnabled(false);
        const QDir modFolder(QFileInfo(target).absoluteDir().absoluteFilePath(u".."_s));
        services.save(services.modsFolder(forGame, false), QFileInfo(modFolder.canonicalPath()).fileName(), u"cars/"_s + QFileInfo(target).fileName(), source->fileName(),
            [this, self = QPointer<IniEditorPage>(q), source, words, target, kept, forGame](const QString &failed) {
                if (!self)
                    return;
                if (!failed.isEmpty()) {
                    changed();
                    message(q, u"Save car file"_s, u"The car file was not saved.\n\n"_s + failed);
                    return;
                }
                QString ignored;
                writeFile(kept + u".saved"_s, digest(words.toUtf8()), &ignored);
                if (path == target) {
                    loaded = words;
                    changed();
                }
                services.status(u"Saved %1."_s.arg(QFileInfo(target).fileName()) + restartHint(services, forGame));
            });
    }

    void newCar();
};

// A new mod with one car, for a car made from scratch.
void IniEditorPage::Private::newCar()
{
    const QString mods = services.modsFolder(key(), true);
    if (mods.isEmpty())
        return;
    const bool gt3 = key() == u"gt3r"_s;
    QDialog dialog(q);
    dialog.setWindowTitle(u"New car for "_s + gameProfile(key()).label);
    dialog.setMinimumWidth(560);
    auto *column = new QVBoxLayout(&dialog);
    column->addWidget(text(u"Makes a mod folder with a car file ready to edit. Anything you leave out comes from the donor car."_s, "muted", &dialog));
    auto *form = new QFormLayout();
    form->setFieldGrowthPolicy(QFormLayout::AllNonFixedFieldsGrow);
    column->addLayout(form);
    const auto line = [&](const QString &title, const QString &value = {}, const QString &hint = {}) {
        auto *edit = new QLineEdit(value, &dialog);
        edit->setAccessibleName(title);
        edit->setPlaceholderText(hint);
        form->addRow(title, edit);
        return edit;
    };
    auto *name = line(u"Car name"_s, {}, u"Such as Skyline GT-R V-Spec"_s);
    auto *label = line(u"Label"_s, {}, u"a-z, 0-9 and _"_s);
    label->setMaxLength(40);
    auto *maker = new QComboBox(&dialog);
    maker->setAccessibleName(u"Maker"_s);
    maker->setEditable(true);
    maker->setInsertPolicy(QComboBox::NoInsert);
    QStringList makers;
    for (const CarSpec &from : std::as_const(discCars))
        makers.append(from.maker);
    for (const ModCar &from : std::as_const(cars))
        makers.append(from.file.value(u"car"_s, u"maker"_s));
    makers.removeAll(QString());
    makers.removeDuplicates();
    makers.sort(Qt::CaseInsensitive);
    maker->addItems(makers);
    maker->setEditText({});
    form->addRow(u"Maker"_s, maker);
    auto *dealer = new QCheckBox(u"This maker is new to the game: add a dealer"_s, &dialog);
    auto *region = new QComboBox(&dialog);
    region->setAccessibleName(u"Dealer country"_s);
    const QList<QPair<QString, QString>> places = gt3 ?
        QList<QPair<QString, QString>>{{u"Japan"_s, u"jp"_s}, {u"United States"_s, u"us"_s}, {u"United Kingdom"_s, u"uk"_s}, {u"Germany"_s, u"gr"_s},
            {u"France"_s, u"fr"_s}, {u"Italy"_s, u"it"_s}, {u"Belgium"_s, u"bel"_s}, {u"Australia"_s, u"aus"_s}} :
        QList<QPair<QString, QString>>{{u"Japan"_s, u"JP"_s}, {u"United States"_s, u"US"_s}, {u"United Kingdom"_s, u"GB"_s}, {u"Germany"_s, u"DE"_s},
            {u"France"_s, u"FR"_s}, {u"Italy"_s, u"IT"_s}, {u"Australia"_s, u"AU"_s}, {u"South Korea"_s, u"KR"_s}, {u"Belgium"_s, u"BE"_s},
            {u"Netherlands"_s, u"NL"_s}, {u"Sweden"_s, u"SE"_s}, {u"Spain"_s, u"ES"_s}};
    for (const auto &[country, code] : places)
        region->addItem(country, code);
    region->setEnabled(false);
    QObject::connect(dealer, &QCheckBox::toggled, region, &QWidget::setEnabled);
    form->addRow(QString(), dealer);
    form->addRow(u"Dealer country"_s, region);
    auto *year = new QSpinBox(&dialog);
    year->setButtonSymbols(QAbstractSpinBox::NoButtons);
    year->setRange(1886, 2100);
    year->setValue(2000);
    form->addRow(u"Year"_s, year);
    auto *price = new QSpinBox(&dialog);
    price->setButtonSymbols(QAbstractSpinBox::NoButtons);
    price->setRange(0, 100000000);
    price->setSingleStep(1000);
    price->setValue(30000);
    price->setSuffix(u" Cr."_s);
    form->addRow(u"Price"_s, price);
    auto *category = new QComboBox(&dialog);
    for (const CarField &field : carFields(key()))
        if (field.key == u"category"_s)
            category->addItems(field.choices);
    form->addRow(u"Category"_s, category);
    QComboBox *donorBox = nullptr;
    QLineEdit *donorLine = nullptr;
    if (discCars.isEmpty()) {
        donorLine = line(u"Donor car"_s, {}, u"A disc car's label, such as r34_gtr_v_99"_s);
    } else {
        donorBox = searchBox(&dialog, u"Donor car"_s);
        QSet<QString> used;
        for (const CarSpec &from : std::as_const(discCars)) {
            QString item = from.title() + u" — "_s + from.engineText();
            if (used.contains(item))
                item += u" ["_s + from.label + u']';
            used.insert(item);
            donorBox->addItem(item, from.label);
        }
        form->addRow(u"Donor car"_s, donorBox);
    }
    auto *fillIn = new QCheckBox(u"Fill in the donor's engine, gearbox, tires and weight as a starting point"_s, &dialog);
    fillIn->setChecked(donorBox != nullptr);
    fillIn->setVisible(donorBox != nullptr);
    form->addRow(QString(), fillIn);
    auto *body = new QLineEdit(&dialog);
    body->setAccessibleName(u"Body model"_s);
    body->setPlaceholderText(u"Optional .glb; without one, the donor's body is used"_s);
    auto *browse = new QPushButton(u"Browse…"_s, &dialog);
    auto *bodyRow = new QHBoxLayout();
    bodyRow->addWidget(body, 1);
    bodyRow->addWidget(browse);
    form->addRow(u"Body model"_s, bodyRow);
    auto *author = line(u"Author"_s, QSettings().value(u"iniEditor/author"_s).toString());
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, &dialog);
    auto *go = buttons->addButton(u"Create car"_s, QDialogButtonBox::AcceptRole);
    go->setObjectName(u"download"_s);
    column->addWidget(buttons);
    QObject::connect(browse, &QPushButton::clicked, &dialog, [&] {
        const QString chosen = QFileDialog::getOpenFileName(&dialog, u"Choose the car's body"_s, {}, u"Binary glTF (*.glb)"_s);
        if (!chosen.isEmpty())
            body->setText(chosen);
    });
    bool typed = false;
    QObject::connect(name, &QLineEdit::textEdited, &dialog, [&](const QString &now) {
        if (!typed)
            label->setText(labelFrom(now));
    });
    QObject::connect(label, &QLineEdit::textEdited, &dialog, [&] { typed = true; });
    QObject::connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    QString made;
    QObject::connect(buttons, &QDialogButtonBox::accepted, &dialog, [&] {
        const QString id = label->text(), donor = donorBox ? donorBox->currentData().toString() : donorLine->text().trimmed();
        const QString to = mods + u'/' + id, brand = oneLine(maker->currentText());
        const CarSpec *from = findCar(discCars, donor);
        CarFile out(u"; %1, made with GT Mod Manager.\n; What this file leaves out comes from the donor car.\n\n[car]\n"_s.arg(oneLine(name->text())));
        const QString c = u"car"_s;
        out.set(c, u"label"_s, id);
        out.set(c, u"name"_s, name->text());
        out.set(c, u"maker"_s, brand);
        out.set(c, u"year"_s, QString::number(year->value()));
        out.set(c, u"price"_s, QString::number(price->value()));
        out.set(c, u"category"_s, category->currentText());
        out.set(c, u"donor"_s, donor);
        const bool own = !body->text().trimmed().isEmpty();
        if (own)
            out.set(c, u"fit_body"_s, u"no"_s);
        if (fillIn->isChecked() && from)
            for (const CarField &field : carFields(key()))
                if (field.section != c)
                    out.set(field.section, field.key, from->value(field.section + u'.' + field.key));
        if (own)
            out.set(u"model"_s, u"file"_s, u"models/"_s + id + u".glb"_s);
        out.set(u"dealer"_s, u"for_sale"_s, u"yes"_s);
        QStringList errors = carProblems(out, key());
        if (validLabel(id)) {
            bool taken = findCar(discCars, id) != nullptr;
            for (const ModCar &other : std::as_const(cars))
                taken = taken || other.file.value(c, u"label"_s) == id;
            if (taken)
                errors.append(u"Label: another car already has \"%1\"."_s.arg(id));
            else if (QFileInfo::exists(to))
                errors.append(u"The mods folder already has a folder named %1."_s.arg(id));
        }
        const QString makerKey = labelFrom(brand);
        if (dealer->isChecked() && makerKey.isEmpty())
            errors.append(u"Maker: name the new maker."_s);
        QByteArray model;
        if (own) {
            QFile glb(body->text().trimmed());
            if (glb.open(QIODevice::ReadOnly))
                model = glb.readAll();
            if (!model.startsWith("glTF"))
                errors.append(u"Body model: choose a binary glTF (.glb) file."_s);
        }
        if (!errors.isEmpty()) {
            message(&dialog, u"New car"_s, errors.join(u'\n'));
            return;
        }
        CarFile mod(u"[mod]\n"_s);
        mod.set(u"mod"_s, u"name"_s, name->text());
        mod.set(u"mod"_s, u"version"_s, u"1.0"_s);
        mod.set(u"mod"_s, u"author"_s, author->text());
        mod.set(u"mod"_s, u"description"_s, u"Adds the "_s + (brand.isEmpty() ? QString() : brand + u' ') + name->text());
        QString error;
        bool good = true;
        for (const QString &sub : {u"models"_s, u"images"_s})
            if (!QDir().mkpath(to + u'/' + sub)) {
                good = false;
                error = u"Could not make the folder %1."_s.arg(QDir::toNativeSeparators(to + u'/' + sub));
            }
        if (good && gt3)
            good = addPictures(out, carPictures(services, own ? body->text().trimmed() : donor), to, id, &error);
        if (good && own)
            good = writeFile(to + u"/models/"_s + id + u".glb"_s, model, &error);
        if (good && dealer->isChecked()) {
            CarFile brandFile(u"[maker]\n"_s);
            brandFile.set(u"maker"_s, u"name"_s, brand);
            brandFile.set(u"maker"_s, gt3 ? u"region"_s : u"country"_s, region->currentData().toString());
            good = writeFile(to + u"/makers/"_s + makerKey + u".ini"_s, brandFile.text().toUtf8(), &error);
        }
        good = good && writeFile(to + u"/cars/"_s + id + u".ini"_s, out.text().toUtf8(), &error) &&
            writeFile(to + u"/mod.ini"_s, mod.text().toUtf8(), &error);
        if (!good) {
            message(&dialog, u"New car"_s, error);
            return;
        }
        QSettings().setValue(u"iniEditor/author"_s, author->text());
        made = to + u"/cars/"_s + id + u".ini"_s;
        dialog.accept();
    });
    if (dialog.exec() != QDialog::Accepted)
        return;
    list(made);
    services.status(u"Created %1."_s.arg(QDir::toNativeSeparators(made)) + restartHint(services, key()));
}

IniEditorPage::IniEditorPage(CarServices services, QWidget *parent) : QWidget(parent), d(new Private)
{
    d->q = this;
    d->services = std::move(services);
    setObjectName(u"iniEditorPage"_s);
    auto *column = new QVBoxLayout(this);
    column->setContentsMargins(20, 20, 20, 14);
    column->setSpacing(10);
    auto *head = new QHBoxLayout();
    head->addWidget(text(u"INI Editor"_s, "pageTitle", this), 1);
    d->game = gameBox(this);
    head->addWidget(d->game);
    column->addLayout(head);
    column->addWidget(text(u"Change a mod car's settings, or make a new car from scratch."_s, "muted", this));
    auto *pick = new QHBoxLayout();
    d->car = searchBox(this, u"Car file"_s);
    d->fresh = new QPushButton(u"New car…"_s, this);
    d->disc = new QPushButton(u"Choose disc image…"_s, this);
    d->disc->setToolTip(u"With your disc's cars, donors and engine sounds are drop-down lists and the donor's figures show in empty fields."_s);
    d->disc->hide();
    pick->addWidget(d->car, 1);
    pick->addWidget(d->fresh);
    pick->addWidget(d->disc);
    column->addLayout(pick);
    d->empty = text(u"Choose a car above. Cars that are only on the game's disc have no car file: make a hybrid of one, or a new car with it as the donor."_s, "muted", this);
    column->addWidget(d->empty);
    d->tabs = new QTabWidget(this);
    d->scroll = new QScrollArea(d->tabs);
    d->scroll->setWidgetResizable(true);
    d->scroll->setFrameShape(QFrame::NoFrame);
    d->scroll->setStyleSheet(u"QScrollArea { background: #101218; border: 0; }"_s);
    d->raw = new QPlainTextEdit(d->tabs);
    d->raw->setAccessibleName(u"Car file text"_s);
    d->raw->setLineWrapMode(QPlainTextEdit::NoWrap);
    d->tabs->addTab(d->scroll, u"Settings"_s);
    d->tabs->addTab(d->raw, u"Text"_s);
    column->addWidget(d->tabs, 1);
    d->problems = text({}, "problems", this);
    column->addWidget(d->problems);
    auto *actions = new QHBoxLayout();
    d->save = new QPushButton(u"Save"_s, this);
    d->save->setObjectName(u"download"_s);
    d->save->setShortcut(QKeySequence::Save);
    d->revert = new QPushButton(u"Undo changes"_s, this);
    d->original = new QPushButton(u"Load original"_s, this);
    d->original->setToolTip(u"Brings back the file as it was before this app first changed it. Save to keep it."_s);
    d->folder = new QPushButton(u"Open folder"_s, this);
    d->state = text({}, "muted", this);
    d->state->setWordWrap(false);
    actions->addWidget(d->save);
    actions->addWidget(d->revert);
    actions->addWidget(d->original);
    actions->addWidget(d->folder);
    actions->addStretch();
    actions->addWidget(d->state);
    column->addLayout(actions);
    column->addStretch(0);

    connect(d->game, &QComboBox::currentIndexChanged, this, [this, before = 0](int now) mutable {
        if (!confirmLeave()) {
            const QSignalBlocker block(d->game);
            d->game->setCurrentIndex(before);
            return;
        }
        before = now;
        d->discCars.clear();
        d->list({});
        d->readDisc(false);
    });
    connect(d->car, &QComboBox::currentIndexChanged, this, [this](int now) {
        if (now < 0)
            return;
        const QString to = d->cars[d->car->itemData(now).toInt()].path;
        if (to == d->path)
            return;
        if (!confirmLeave()) {
            const QSignalBlocker block(d->car);
            for (int i = 0; i < d->cars.size(); ++i)
                if (d->cars[i].path == d->path)
                    d->car->setCurrentIndex(i);
            return;
        }
        d->load(to);
    });
    connect(d->fresh, &QPushButton::clicked, this, [this] {
        if (confirmLeave())
            d->newCar();
    });
    connect(d->disc, &QPushButton::clicked, this, [this] { d->readDisc(true); });
    connect(d->tabs, &QTabWidget::currentChanged, this, [this](int tab) {
        if (tab == 1)
            d->showText();
        else
            d->rebuild(true);
    });
    connect(d->raw, &QPlainTextEdit::textChanged, this, [this] {
        QString words = d->raw->toPlainText();
        if (d->crlf)
            words.replace(u'\n', "\r\n"_L1);
        d->file = CarFile(words);
        d->changed();
    });
    connect(d->save, &QPushButton::clicked, this, [this] { d->store(); });
    connect(d->revert, &QPushButton::clicked, this, [this] {
        d->file = CarFile(d->loaded);
        d->showText();
        d->rebuild(true);
    });
    connect(d->original, &QPushButton::clicked, this, [this] {
        if (const auto words = readText(d->keptPath() + u".ini"_s)) {
            d->file = CarFile(*words);
            d->showText();
            d->rebuild(true);
        }
    });
    connect(d->folder, &QPushButton::clicked, this, [this] {
        QDesktopServices::openUrl(QUrl::fromLocalFile(QFileInfo(d->path).absoluteDir().absoluteFilePath(u".."_s)));
    });
    d->rebuild(false);
}

IniEditorPage::~IniEditorPage() = default;

void IniEditorPage::activate()
{
    if (!d->dirty())
        d->list(d->path);
    d->readDisc(false);
}

void IniEditorPage::open(const QString &game, const QString &path)
{
    if (!confirmLeave())
        return;
    {
        const QSignalBlocker block(d->game);
        if (d->key() != game)
            d->discCars.clear();
        d->game->setCurrentIndex(d->game->findData(game));
    }
    d->list(path);
    d->readDisc(false);
}

bool IniEditorPage::confirmLeave()
{
    if (!d->dirty())
        return true;
    if (!ask(this, u"Unsaved changes"_s, u"Discard your changes to %1?"_s.arg(QFileInfo(d->path).fileName()), u"Discard"_s))
        return false;
    d->file = CarFile(d->loaded);
    d->showText();
    d->rebuild(true);
    return true;
}
