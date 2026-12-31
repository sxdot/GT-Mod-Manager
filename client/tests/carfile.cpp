#include <algorithm>
#include "carfile.h"
#include "carpages.h"
#include "modcheck.h"
#include "theme.h"

#include <QApplication>
#include <QComboBox>
#include <QDebug>
#include <QDir>
#include <QFile>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSettings>
#include <QStandardPaths>
#include <QTemporaryDir>
#include <QTimer>

using namespace Qt::StringLiterals;

static int failures = 0;
#define CHECK(condition) do { if (!(condition)) { qCritical() << "line" << __LINE__ << #condition; ++failures; } } while (false)

static QString read(const QString &path)
{
    QFile file(path);
    return file.open(QIODevice::ReadOnly) ? QString::fromUtf8(file.readAll()) : QString();
}

static void write(const QString &path, const QString &words)
{
    QDir().mkpath(QFileInfo(path).absolutePath());
    QFile file(path);
    if (file.open(QIODevice::WriteOnly))
        file.write(words.toUtf8());
}

int main(int argc, char **argv)
{
    QApplication app(argc, argv);
    QTemporaryDir temp;
    QStandardPaths::setTestModeEnabled(true);
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, temp.path());
    app.setStyleSheet(desktopTheme());

    // Comments, order, unknown keys and line ends survive; only the value changes.
    const QString source = u"; mine\r\n[car]\r\nlabel = a_car   ; the id\r\nName=Old\r\ndonor = x\r\n\r\n[lamps]\r\nhead = 1 2 3\r\n[Paints] ; order\r\nRed = #C81010\r\n"_s;
    CarFile file(source);
    CHECK(file.text() == source);
    CHECK(file.value(u"car"_s, u"label"_s) == u"a_car"_s);
    CHECK(file.value(u"paints"_s, u"red"_s) == u"#C81010"_s);
    file.set(u"car"_s, u"label"_s, u"b"_s);
    file.set(u"car"_s, u"name"_s, u"New\nname"_s);
    file.set(u"car"_s, u"year"_s, u"1999"_s);
    file.set(u"body"_s, u"weight_kg"_s, u"1200"_s);
    CHECK(file.text() == u"; mine\r\n[car]\r\nlabel = b       ; the id\r\nName=New name\r\ndonor = x\r\nyear = 1999\r\n\r\n[lamps]\r\nhead = 1 2 3\r\n"
        u"[Paints] ; order\r\nRed = #C81010\r\n\r\n[body]\r\nweight_kg = 1200\r\n"_s);
    file.set(u"car"_s, u"year"_s, {});
    CHECK(!file.has(u"car"_s, u"year"_s));
    CHECK(carProblems(file, u"gt3r"_s).isEmpty());

    for (const auto &[section, key, bad] : {std::tuple{u"tires"_s, u"front"_s, u"203/40R17"_s}, {u"drivetrain"_s, u"gears"_s, u"3 2 1 1 1 1 1 1"_s},
             {u"powertrain"_s, u"curve"_s, u"1000:10"_s}, {u"drivetrain"_s, u"drive"_s, u"XX"_s}, {u"powertrain"_s, u"max_rpm"_s, u"90000"_s},
             {u"model"_s, u"file"_s, u"../x.glb"_s}, {u"car"_s, u"label"_s, u"Bad Label"_s}}) {
        CarFile broken = file;
        broken.set(section, key, bad);
        CHECK(!carProblems(broken, u"gt3r"_s).isEmpty());
    }
    CHECK(labelFrom(u"Citroën C4 (WRC) '05"_s) == u"citroen_c4_wrc_05"_s);

    // [model] exhaust (GT4 Revisited, GT4 R-Spec), driver, [parts] and [sounds] (GT4 R-Spec only)
    const auto has = [](const QString &game, const QString &key, const QString &section = u"model"_s) {
        const auto &fields = carFields(game);
        return std::any_of(fields.cbegin(), fields.cend(), [&](const CarField &f) { return f.section == section && f.key == key; });
    };
    CHECK(!has(u"gt3r"_s, u"exhaust"_s) && has(u"gt4r"_s, u"exhaust"_s) && has(u"specii"_s, u"exhaust"_s));
    CHECK(!has(u"gt3r"_s, u"driver"_s) && !has(u"gt4r"_s, u"driver"_s) && has(u"specii"_s, u"driver"_s));
    CHECK(!has(u"gt4r"_s, u"not_sold"_s, u"parts"_s) && has(u"specii"_s, u"not_sold"_s, u"parts"_s));
    CHECK(!has(u"gt4r"_s, u"blow_off"_s, u"sounds"_s) && has(u"specii"_s, u"blow_off"_s, u"sounds"_s));
    for (const QString &good : {u"0.4 0.3 -2.1, -0.4 0.3 -2.1"_s, u"0.45 0.28 -2.15 0.05 0.0 -1.0"_s}) {
        CarFile f = file;
        f.set(u"model"_s, u"exhaust"_s, good);
        CHECK(carProblems(f, u"gt4r"_s).isEmpty());
    }
    for (const QString &bad : {u"0.4 0.3"_s, u"0.4 0.3 -2.1 1"_s, u"a b c"_s}) {
        CarFile f = file;
        f.set(u"model"_s, u"exhaust"_s, bad);
        CHECK(!carProblems(f, u"gt4r"_s).isEmpty());
    }
    {
        CarFile f = file;
        f.set(u"model"_s, u"driver"_s, u"no"_s);
        CHECK(carProblems(f, u"specii"_s).isEmpty());
    }

    const QString specs = u"#disc\tX\tY\n"
        u"base_99\tBase\tMAKER\t1999\tcar.price=1000\tcar.dealer=jp\tbody.weight_kg=1000\tpowertrain.type=engine\tpowertrain.curve=1000:100 6000:120\tpowertrain.rated_kw=75\t"
        u"powertrain.output_pct=110\tpowertrain.max_rpm=7000\tpowertrain.layout=L4\tpowertrain.aspiration=NA\tpowertrain.sound_id=10\tdrivetrain.drive=FF\t"
        u"drivetrain.gears=3 2 1\tdrivetrain.final_drive=4\ttires.front=195/60R15\ttires.rear=195/60R15\n"
        u"fast_01\tFast\tOTHER\t2001\tcar.dealer=us\t"
        u"body.weight_kg=1500\tpowertrain.type=engine\tpowertrain.curve=1000:400 7000:500\tpowertrain.rated_kw=366\tpowertrain.output_pct=100\t"
        u"powertrain.max_rpm=8000\tpowertrain.layout=V12\tpowertrain.aspiration=TURBO\tpowertrain.sound_id=20\tdrivetrain.drive=AWD\tdrivetrain.front_torque_pct=35\t"
        u"drivetrain.gears=3.1 2.1 1.5 1.1 0.9\tdrivetrain.final_drive=3.5\ttires.front=245/40R18\ttires.rear=245/40R18\n"_s;
    const QList<CarSpec> cars = parseCarSpecs(specs);
    CHECK(cars.size() == 2 && cars[0].label == u"base_99"_s && cars[1].value(u"powertrain.sound_id"_s) == u"20"_s);
    // A mod car's own curve drops the donor's output factor; scaled power follows its donor's curve.
    const CarSpec own = resolveCar(CarFile(u"[car]\nlabel=m\nname=M\ndonor=base_99\n[powertrain]\ncurve = 1000:50 5000:60\n"_s), &cars[0]);
    CHECK(own.value(u"powertrain.output_pct"_s).isEmpty() && own.value(u"powertrain.sound_id"_s) == u"10"_s);
    const CarSpec scaled = resolveCar(CarFile(u"[car]\nlabel=m\nname=M\ndonor=base_99\n[powertrain]\npower_hp = 200\n"_s), &cars[0]);
    CHECK(std::abs(peakPower(scaled.value(u"powertrain.curve"_s), 100) - 149.14 * 1.35962) < 1);
    CarFile swapped(u"[car]\nlabel=m\n[powertrain]\npower_kw = 50\nsound_id = 7\n"_s);
    applyPart(swapped, CarPart::Engine, cars[1]);
    CHECK(!swapped.has(u"powertrain"_s, u"power_kw"_s) && swapped.value(u"powertrain"_s, u"layout"_s) == u"V12"_s);
    CHECK(swapped.value(u"powertrain"_s, u"sound_id"_s) == u"7"_s);
    applyPart(swapped, CarPart::Drive, cars[1]);
    applyPart(swapped, CarPart::Drive, cars[0]);
    CHECK(swapped.value(u"drivetrain"_s, u"drive"_s) == u"FF"_s && !swapped.has(u"drivetrain"_s, u"front_torque_pct"_s));
    CHECK(usesRecords(CarFile(u"[car]\nrecords = a.records\ndonor = x\n"_s), u"gt3r"_s));
    CHECK(!usesRecords(CarFile(u"[car]\nrecords = a.records\ndonor = x\n"_s), u"gt4r"_s));

    // The pages: a hybrid of a disc car, then an edit of it.
    const QString mods = temp.filePath(u"mods"_s);
    write(mods + u"/some/mod.ini"_s, u"[mod]\nname = Some\n"_s);
    write(mods + u"/some/models/m.glb"_s, u"glTF-body"_s);
    write(mods + u"/some/cars/mod_car.ini"_s, u"[car]\nlabel = mod_car\nname = Modded\nmaker = OTHER\ndonor = fast_01\n[model]\nfile = models/m.glb\n"_s);
    QString status, opened;
    CarServices services;
    services.modsFolder = [&](const QString &game, bool) { return game == u"gt3r"_s ? mods : QString(); };
    services.specs = [&](const QString &game, bool, CarServices::SpecsDone done) { done(game == u"gt3r"_s ? cars : QList<CarSpec>(), {}); };
    services.save = [&](const QString &folder, const QString &mod, const QString &name, const QString &from, std::function<void(const QString &)> done) {
        write(folder + u'/' + mod + u'/' + name, read(from));
        done({});
    };
    services.pictures = [&](const QString &car, const QString &folder, const QString &name, std::function<void(const QString &)> done) {
        QTimer::singleShot(0, [=] {
            write(folder + u'/' + name + u".png"_s, u"photo of "_s + QFileInfo(car).fileName());
            write(folder + u'/' + name + u"_thumb.png"_s, u"thumb of "_s + QFileInfo(car).fileName());
            done({});
        });
    };
    services.gameRunning = [](const QString &) { return false; };
    services.status = [&](const QString &words) { status = words; };
    services.edit = [&](const QString &, const QString &path) { opened = path; };
    const auto box = [](QWidget &page, const QString &name) -> QComboBox * {
        for (auto *item : page.findChildren<QComboBox *>())
            if (item->accessibleName() == name)
                return item;
        return nullptr;
    };
    const auto button = [](QWidget &page, const QString &name) -> QPushButton * {
        for (auto *item : page.findChildren<QPushButton *>())
            if (item->text() == name)
                return item;
        return nullptr;
    };
    const auto choose = [](QComboBox *item, const QString &part) {
        const int at = item ? item->findText(part, Qt::MatchContains) : -1;
        CHECK(at >= 0);
        if (at >= 0)
            item->setCurrentIndex(at);
    };
    QTimer dialogs; // any question left open would hang the test
    QObject::connect(&dialogs, &QTimer::timeout, [&] {
        if (auto *prompt = qobject_cast<QMessageBox *>(QApplication::activeModalWidget())) {
            qCritical() << "unexpected message" << prompt->text();
            ++failures;
            prompt->reject();
        }
    });
    dialogs.start(100);
    HybridPage hybrid(services, nullptr);
    hybrid.resize(900, 900);
    hybrid.show();
    hybrid.activate();
    choose(box(hybrid, u"Base car"_s), u"Base"_s);
    choose(box(hybrid, u"Engine donor"_s), u"V12"_s);
    choose(box(hybrid, u"Drivetrain donor"_s), u"Fast"_s);
    button(hybrid, u"Create hybrid"_s)->click();
    const QString made = mods + u"/hybrid_base_99_hybrid/cars/base_99_hybrid.ini"_s;
    const CarFile result(read(made));
    CHECK(result.value(u"car"_s, u"donor"_s) == u"base_99"_s);
    CHECK(result.value(u"powertrain"_s, u"aspiration"_s) == u"TURBO"_s);
    CHECK(result.value(u"car"_s, u"maker"_s) == u"MAKER"_s);
    const auto labels = hybrid.findChildren<QLabel *>();
    CHECK(box(hybrid, u"Dealer"_s)->findText(u"OTHER"_s) > 0);
    CHECK(std::any_of(labels.cbegin(), labels.cend(),
        [](const QLabel *words) { return words->isVisibleTo(words->window()) && words->text().contains(u"the MAKER dealer"_s); }));
    CHECK(result.value(u"powertrain"_s, u"sound_id"_s) == u"20"_s);
    CHECK(result.value(u"drivetrain"_s, u"front_torque_pct"_s) == u"35"_s);
    CHECK(!result.has(u"drivetrain"_s, u"gears"_s));
    CHECK(carProblems(result, u"gt3r"_s).isEmpty());
    CHECK(box(hybrid, u"Engine donor"_s)->currentText().contains(u"V12"_s) && box(hybrid, u"Drivetrain donor"_s)->currentText().contains(u"Fast"_s));
    button(hybrid, u"Edit in INI Editor"_s)->click();
    CHECK(opened == made);
    choose(box(hybrid, u"Base car"_s), u"Modded"_s);
    button(hybrid, u"Create hybrid"_s)->click();
    CHECK(read(mods + u"/hybrid_mod_car_hybrid/models/m.glb"_s) == u"glTF-body"_s);
    CHECK(result.value(u"dealer"_s, u"thumb"_s) == u"images/base_99_hybrid_thumb.png"_s);
    CHECK(read(mods + u"/hybrid_base_99_hybrid/images/base_99_hybrid_thumb.png"_s) == u"thumb of base_99"_s);
    CHECK(read(mods + u"/hybrid_base_99_hybrid/images/base_99_hybrid.png"_s) == u"photo of base_99"_s);
    CHECK(read(mods + u"/hybrid_mod_car_hybrid/images/mod_car_hybrid_thumb.png"_s) == u"thumb of m.glb"_s);

    IniEditorPage editor(services, nullptr);
    editor.resize(1000, 800);
    editor.show();
    editor.open(u"gt3r"_s, made);
    QCoreApplication::processEvents();
    choose(box(editor, u"Induction type"_s), u"SuperCharger"_s);
    choose(box(editor, u"Drivetrain"_s), u"RR"_s);
    CHECK(button(editor, u"Save"_s)->isEnabled());
    const QString before = read(made);
    button(editor, u"Save"_s)->click();
    CHECK(CarFile(read(made)).value(u"powertrain"_s, u"aspiration"_s) == u"SuperCharger"_s);
    CHECK(CarFile(read(made)).value(u"drivetrain"_s, u"drive"_s) == u"RR"_s);
    CHECK(!button(editor, u"Save"_s)->isEnabled());
    CHECK(button(editor, u"Load original"_s)->isEnabled());
    button(editor, u"Load original"_s)->click();
    button(editor, u"Save"_s)->click();
    CHECK(read(made) == before);
    CHECK(editor.confirmLeave());

    // A car made from scratch.
    QTimer::singleShot(50, [&] {
        auto *dialog = QApplication::activeModalWidget();
        if (!dialog) {
            CHECK(dialog);
            return;
        }
        for (auto *line : dialog->findChildren<QLineEdit *>())
            if (line->accessibleName() == u"Car name"_s) {
                line->setText(u"My Car"_s);
                emit line->textEdited(line->text());
            }
        box(*dialog, u"Maker"_s)->setEditText(u"NEWMAKE"_s);
        choose(box(*dialog, u"Donor car"_s), u"Fast"_s);
        button(*dialog, u"Create car"_s)->click();
    });
    button(editor, u"New car…"_s)->click();
    const CarFile scratch(read(mods + u"/my_car/cars/my_car.ini"_s));
    CHECK(scratch.value(u"car"_s, u"donor"_s) == u"fast_01"_s && scratch.value(u"car"_s, u"maker"_s) == u"NEWMAKE"_s);
    CHECK(scratch.value(u"drivetrain"_s, u"gears"_s) == u"3.1 2.1 1.5 1.1 0.9"_s);
    CHECK(carProblems(scratch, u"gt3r"_s).isEmpty());
    CHECK(read(mods + u"/my_car/"_s + scratch.value(u"dealer"_s, u"thumb"_s)) == u"thumb of fast_01"_s);
    CHECK(QFileInfo(mods + u"/my_car/models"_s).isDir() && CarFile(read(mods + u"/my_car/mod.ini"_s)).value(u"mod"_s, u"name"_s) == u"My Car"_s);
    // Validate: a missing picture, a donor not on the disc, and a folder without mod.ini.
    {
        QTemporaryDir root;
        const QString mod = root.filePath(u"check"_s);
        QDir().mkpath(mod + u"/cars"_s);
        QDir().mkpath(mod + u"/images"_s);
        auto write = [](const QString &path, const QByteArray &text) { QFile f(path); f.open(QIODevice::WriteOnly); f.write(text); };
        write(mod + u"/mod.ini"_s, "[mod]\nname = Check\n");
        write(mod + u"/images/Good.png"_s, "png");
        write(mod + u"/cars/fine.ini"_s, "[car]\nlabel = fine\nname = Fine\ndonor = on_disc\n[dealer]\nthumb = images/Good.png\n");
        write(mod + u"/cars/bad.ini"_s, "[car]\nlabel = bad\nname = Bad\ndonor = elsewhere\n[dealer]\nthumb = images/missing.png\npicture = images/good.png\n");
        const QSet<QString> disc{u"on_disc"_s};
        const QList<ModFinding> found = checkModFolder(mod, u"gt4r"_s, &disc);
        CHECK(found.size() == 1 && found[0].file == u"cars/bad.ini"_s);
        if (found.size() == 1) {
            CHECK(found[0].errors.join(u' ').contains(u"images/missing.png"_s) && found[0].errors.join(u' ').contains(u"elsewhere"_s));
            CHECK(found[0].warnings.join(u' ').contains(u"capital letters"_s));
        }
        // GT4 R-Spec's own rules: a sound that is not there, which GT4 Revisited does not read.
        QFile::remove(mod + u"/cars/bad.ini"_s);
        write(mod + u"/cars/fine.ini"_s, "[car]\nlabel = fine\nname = Fine\ndonor = on_disc\n[model]\ndriver = no\n[sounds]\nturbo = sounds/none.wav\n");
        CHECK(checkModFolder(mod, u"gt4r"_s, &disc).isEmpty());
        const QList<ModFinding> own = checkModFolder(mod, u"specii"_s, &disc);
        CHECK(own.size() == 1 && own[0].errors.isEmpty() && own[0].warnings.join(u' ').contains(u"sounds/none.wav"_s));
        QFile::remove(mod + u"/mod.ini"_s);
        CHECK(!checkModFolder(mod, u"specii"_s).isEmpty() && checkModFolder(mod, u"specii"_s)[0].file.isEmpty());
    }
    return failures ? 1 : 0;
}
