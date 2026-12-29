#include "carfile.h"
#include "modrules.h"

#include <QRegularExpression>
#include <QSet>

#include <algorithm>
#include <cmath>

using namespace Qt::StringLiterals;

namespace {
// A value as the games read it: without a trailing " ; comment" or " # comment".
qsizetype commentAt(const QString &value)
{
    for (qsizetype i = 1; i < value.size(); ++i)
        if ((value[i] == u';' || value[i] == u'#') && (value[i - 1] == u' ' || value[i - 1] == u'\t'))
            return i;
    return -1;
}

QString trimNumber(double value, int decimals)
{
    QString text = QString::number(value, 'f', decimals);
    if (text.contains(u'.')) {
        while (text.endsWith(u'0'))
            text.chop(1);
        if (text.endsWith(u'.'))
            text.chop(1);
    }
    return text;
}

const QStringList engineKeys{u"type"_s, u"curve"_s, u"power_kw"_s, u"power_hp"_s, u"power_ps"_s, u"rated_kw"_s, u"torque_nm"_s,
    u"torque_lbft"_s, u"max_rpm"_s, u"base_rpm"_s, u"idle_rpm"_s, u"output_pct"_s, u"layout"_s, u"aspiration"_s, u"displacement"_s,
    u"regen_g"_s, u"regen_kw"_s, u"regen_torque_nm"_s, u"motor_inertia"_s};

struct PartKeys {
    QString section;
    QStringList keys;
};

PartKeys partKeys(CarPart part)
{
    switch (part) {
    case CarPart::Engine: return {u"powertrain"_s, engineKeys};
    case CarPart::Sound: return {u"powertrain"_s, {u"sound_id"_s}};
    case CarPart::Drive: return {u"drivetrain"_s, {u"drive"_s, u"front_torque_pct"_s}};
    case CarPart::Gearbox: return {u"drivetrain"_s, {u"gears"_s, u"final_drive"_s, u"reverse"_s}};
    case CarPart::Tires: return {u"tires"_s, {u"size"_s, u"front"_s, u"rear"_s}};
    case CarPart::Body: return {u"body"_s, {u"weight_kg"_s, u"front_weight_pct"_s, u"cd"_s, u"frontal_area_m2"_s}};
    }
    return {};
}

bool tireSize(const QString &text, const QString &game)
{
    static const QRegularExpression pattern(u"^(\\d+)/(\\d+)Z?R(\\d+(?:\\.\\d+)?)$"_s, QRegularExpression::CaseInsensitiveOption);
    const auto match = pattern.match(QString(text).remove(u' '));
    if (!match.hasMatch())
        return false;
    const int width = match.captured(1).toInt(), aspect = match.captured(2).toInt();
    const double rim = match.captured(3).toDouble();
    return width % 5 == 0 && aspect % 5 == 0 && width >= 100 && width <= 1275 && aspect >= 5 && aspect <= 100 && rim >= 10 &&
        rim <= 25.5 && (game != u"gt3r"_s || rim == std::floor(rim));
}

QStringList words(const QString &text)
{
    static const QRegularExpression gap(u"[ ,\\t]+"_s);
    return text.split(gap, Qt::SkipEmptyParts);
}
}

CarFile::Line CarFile::parseLine(const QString &text, QString &section)
{
    Line line{text, section, {}, false};
    const QString t = text.trimmed();
    if (t.isEmpty() || t[0] == u';' || t[0] == u'#')
        return line;
    if (t[0] == u'[') {
        const qsizetype close = t.indexOf(u']');
        const QString rest = close < 0 ? t : t.mid(close + 1).trimmed();
        if (close >= 0 && (rest.isEmpty() || rest[0] == u';' || rest[0] == u'#')) {
            section = t.mid(1, close - 1).trimmed().toLower();
            line.section = section;
            line.header = true;
            return line;
        }
    }
    const qsizetype equals = t.indexOf(u'=');
    if (equals > 0)
        line.key = t.left(equals).trimmed().toLower();
    return line;
}

CarFile::CarFile(const QString &text)
{
    if (text.contains("\r\n"_L1))
        eol_ = u"\r\n"_s;
    QString source = text, section;
    if (source.startsWith(QChar(0xFEFF)))
        source.remove(0, 1);
    QStringList lines = source.split(u'\n');
    if (!lines.isEmpty() && lines.last().isEmpty())
        lines.removeLast();
    for (QString &line : lines) {
        if (line.endsWith(u'\r'))
            line.chop(1);
        lines_.append(parseLine(line, section));
    }
}

QString CarFile::text() const
{
    QString out;
    for (const Line &line : lines_)
        out += line.text + eol_;
    return out;
}

QStringList CarFile::sections() const
{
    QStringList out;
    for (const Line &line : lines_)
        if (line.header && !out.contains(line.section))
            out.append(line.section);
    return out;
}

QList<QPair<QString, QString>> CarFile::entries(const QString &section) const
{
    QList<QPair<QString, QString>> out;
    for (const Line &line : lines_) {
        if (line.key.isEmpty() || line.section != section.toLower())
            continue;
        const qsizetype equals = line.text.indexOf(u'=');
        QString value = line.text.mid(equals + 1).trimmed();
        if (const qsizetype at = commentAt(value); at >= 0)
            value.truncate(at);
        out.append({line.text.left(equals).trimmed(), value.trimmed()});
    }
    return out;
}

int CarFile::find(const QString &section, const QString &key) const
{
    const QString s = section.toLower(), k = key.toLower();
    for (int i = int(lines_.size()) - 1; i >= 0; --i)
        if (lines_[i].section == s && lines_[i].key == k)
            return i;
    return -1;
}

bool CarFile::has(const QString &section, const QString &key) const { return find(section, key) >= 0; }

QString CarFile::value(const QString &section, const QString &key) const
{
    const int at = find(section, key);
    if (at < 0)
        return {};
    QString value = lines_[at].text.mid(lines_[at].text.indexOf(u'=') + 1).trimmed();
    if (const qsizetype comment = commentAt(value); comment >= 0)
        value.truncate(comment);
    return value.trimmed();
}

// Where a section's next key goes: after its last key (or its header); a missing section is added at the end.
int CarFile::insertAt(const QString &section)
{
    const QString s = section.toLower();
    int at = -1;
    for (int i = 0; i < lines_.size(); ++i)
        if (lines_[i].section == s && (lines_[i].header || !lines_[i].key.isEmpty()))
            at = i + 1;
    if (at >= 0)
        return at;
    if (!lines_.isEmpty() && !lines_.last().text.trimmed().isEmpty())
        lines_.append({QString(), lines_.last().section, {}, false});
    lines_.append({u'[' + section + u']', s, {}, true});
    return int(lines_.size());
}

void CarFile::set(const QString &section, const QString &key, const QString &value)
{
    const QString v = oneLine(value);
    if (v.isEmpty()) {
        remove(section, key);
        return;
    }
    const int at = find(section, key);
    if (at < 0) {
        const int to = insertAt(section);
        lines_.insert(to, {key + u" = "_s + v, section.toLower(), key.toLower(), false});
        return;
    }
    QString &text = lines_[at].text;
    const qsizetype equals = text.indexOf(u'=');
    const QString rest = text.mid(equals + 1);
    qsizetype start = 0;
    while (start < rest.size() && rest[start].isSpace())
        ++start;
    const QString old = rest.mid(start);
    const qsizetype comment = commentAt(old);
    QString tail;
    if (comment >= 0) {
        // The comment stays in its column where the value leaves room.
        tail = old.mid(comment);
        const qsizetype column = std::max<qsizetype>(comment, v.size() + 1);
        tail = QString(column - v.size(), u' ') + tail;
    }
    text = text.left(equals + 1) + (old.isEmpty() && !start ? u" "_s : rest.left(start)) + v + tail;
}

void CarFile::remove(const QString &section, const QString &key)
{
    for (int at = find(section, key); at >= 0; at = find(section, key))
        lines_.removeAt(at);
}

void CarFile::removeSection(const QString &section)
{
    const QString s = section.toLower();
    lines_.removeIf([&](const Line &line) { return line.section == s; });
}

void CarFile::setEntries(const QString &section, const QList<QPair<QString, QString>> &entries)
{
    const QString s = section.toLower();
    if (entries.isEmpty()) {
        removeSection(section);
        return;
    }
    lines_.removeIf([&](const Line &line) { return line.section == s && !line.key.isEmpty(); });
    int at = insertAt(section);
    for (const auto &[key, value] : entries)
        lines_.insert(at++, {key + u" = "_s + oneLine(value), s, key.toLower(), false});
}

QString oneLine(QString text)
{
    for (QChar &c : text)
        if (c == u'\n' || c == u'\r' || c == u'\t')
            c = u' ';
    return text.trimmed();
}

const QList<CarField> &carFields(const QString &game)
{
    // specii: GT4 SpecII Revisited, GT4 Revisited's fields and its own (`[model] driver`).
    const auto build = [](bool gt3, bool specii) {
        using F = CarField;
        QList<CarField> f;
        const auto add = [&f](const QString &section, const QString &key, const QString &label, F::Kind kind, const QString &help,
                              const QStringList &choices = {}, const QString &unit = {}, double least = 0, double most = 0) {
            f.append({section, key, label, kind, choices, unit, help, least, most});
        };
        const QStringList kinds = gt3 ? QStringList{u"production"_s, u"race"_s, u"rally"_s} : QStringList{u"normal"_s, u"racing"_s, u"tuning"_s, u"concept"_s};
        const QString car = u"car"_s, body = u"body"_s, engine = u"powertrain"_s, drive = u"drivetrain"_s, tires = u"tires"_s,
                      model = u"model"_s, dealer = u"dealer"_s, arcade = u"arcade"_s, sound = u"sound"_s, reference = u"reference"_s;
        add(car, u"label"_s, u"Label"_s, F::Text, u"The car's unique id. Garages, saves and replays use it, so it never changes once the car is in use."_s);
        add(car, u"name"_s, u"Name"_s, F::Text, u"The name the game shows."_s);
        add(car, u"maker"_s, u"Maker"_s, F::Maker, u"The dealer that sells the car: one of the game's makers, or a maker a mod adds."_s);
        add(car, u"year"_s, u"Year"_s, F::Whole, u"The model year."_s, {}, {}, 1800, 2200);
        add(car, u"price"_s, u"Price"_s, F::Whole, u"Its price at the dealer."_s, {}, u"Cr."_s, 0, 4e9);
        add(car, u"category"_s, u"Category"_s, F::Choice, u"The kind of car."_s, kinds);
        add(car, u"donor"_s, u"Donor car"_s, F::Donor, u"A car of the disc that lends everything this file leaves out: suspension, steering, brakes, tire compounds, "
            u"shop upgrades and, without a [model], the body."_s);
        add(car, u"fit_body"_s, u"Fit the donor's body"_s, F::YesNo, u"Stretches the donor's body to the dimensions below."_s);
        add(car, u"driver_side"_s, u"Driver's side"_s, F::Choice,
            specii ? u"Where the driver sits. center is for single-seaters: GT4 R-Spec 1.2.0-rc1 and older leave the car out for it."_s : u"Where the driver sits."_s,
            specii ? QStringList{u"left"_s, u"center"_s, u"right"_s} : QStringList{u"left"_s, u"right"_s});

        add(engine, u"type"_s, u"Power source"_s, F::Choice, gt3 ? u"GT3 Revisited still races an electric car with its donor's engine."_s :
            specii ? u"GT4 R-Spec has engines only."_s : u"An engine, or an electric motor."_s,
            specii ? QStringList{u"engine"_s} : QStringList{u"engine"_s, u"electric"_s});
        add(engine, u"layout"_s, u"Engine type"_s, F::Suggest, u"The engine's layout as the specs show it. The torque curve and the sound decide how it drives and sounds."_s,
            {u"L3"_s, u"L4"_s, u"L5"_s, u"L6"_s, u"V6"_s, u"V8"_s, u"V10"_s, u"V12"_s, u"W12"_s, u"W16"_s, u"Boxer4"_s, u"Boxer6"_s, u"Rotor2"_s, u"Rotor3"_s, u"Rotor4"_s});
        add(engine, u"aspiration"_s, u"Induction type"_s, F::Suggest, u"As the specs show it. It adds no power by itself: change the torque curve too, or copy a turbo car's engine."_s,
            gt3 ? QStringList{u"NA"_s, u"TURBO"_s, u"SuperCharger"_s} : QStringList{u"NA"_s, u"TURBO"_s, u"SUPERCHARGER"_s});
        add(engine, u"displacement"_s, u"Displacement"_s, F::Text, u"As the specs show it, such as 1998cc."_s);
        add(engine, u"sound_id"_s, u"Engine sound"_s, F::Sound, u"Another car's engine sound from the disc."_s);
        add(engine, u"curve"_s, u"Torque curve"_s, F::Curve, gt3 ? u"rpm:Nm points, at most 16."_s : u"rpm:Nm points, at most 24."_s);
        add(engine, u"power_kw"_s, u"Power"_s, F::Number, u"Without a torque curve, the donor's curve is scaled to this power."_s, {}, u"kW"_s, 0, 5000);
        add(engine, u"torque_nm"_s, u"Torque"_s, F::Number, u"The torque the specs show."_s, {}, u"Nm"_s, 0, 6400);
        add(engine, u"rated_kw"_s, u"Power shown"_s, F::Number, u"The power the specs show, when it differs from the curve's."_s, {}, u"kW"_s, 0, 5000);
        add(engine, u"output_pct"_s, u"Output factor"_s, F::Whole, u"The game's hidden factor on the whole curve; most cars have 100 to 120."_s, {}, u"%"_s, 1, 255);
        add(engine, u"max_rpm"_s, u"Rev limit"_s, F::Whole, u"The rev limiter."_s, {}, u"rpm"_s, 1000, 25500);
        add(engine, u"idle_rpm"_s, u"Idle speed"_s, F::Whole, u"The engine's idle speed."_s, {}, u"rpm"_s, 0, 2550);
        if (gt3) {
            add(engine, u"base_rpm"_s, u"Base speed (electric)"_s, F::Whole, u"Where a motor's full torque ends."_s, {}, u"rpm"_s, 0, 25500);
            add(engine, u"regen_g"_s, u"Regeneration (electric)"_s, F::Number, u"Deceleration when the accelerator is released."_s, {}, u"g"_s, 0, 2);
        }

        add(drive, u"drive"_s, u"Drivetrain"_s, F::Choice, u"FF: front-wheel drive. FR, MR and RR: rear-wheel drive with the engine in front, in the middle or in the rear. AWD: all wheels."_s,
            {u"FF"_s, u"FR"_s, u"MR"_s, u"RR"_s, u"AWD"_s});
        add(drive, u"front_torque_pct"_s, u"Front torque share"_s, F::Whole, u"All-wheel drive only: the front axle's share."_s, {}, u"%"_s, 1, 99);
        add(drive, u"gears"_s, u"Gear ratios"_s, F::Gears, gt3 ? u"First gear first, separated by spaces; at most 7."_s : u"First gear first, separated by spaces; at most 11."_s);
        add(drive, u"final_drive"_s, u"Final drive"_s, F::Number, u"Higher accelerates harder, lower tops out faster."_s, {}, {}, 0.1, 32);
        add(drive, u"reverse"_s, u"Reverse ratio"_s, F::Number, u"The reverse gear."_s, {}, {}, -32, 32);

        add(tires, u"front"_s, u"Front tires"_s, F::Tire, u"Such as 225/45R17; width and aspect in steps of 5."_s);
        add(tires, u"rear"_s, u"Rear tires"_s, F::Tire, u"Such as 255/40R17; width and aspect in steps of 5."_s);
        add(tires, u"grip_pct"_s, u"Street tire grip"_s, F::Number, u"The grip of the street compounds against the donor's."_s, {}, u"%"_s, 1, 400);

        add(body, u"weight_kg"_s, u"Weight"_s, F::Whole, u"Curb weight without the driver."_s, {}, u"kg"_s, 100, 65535);
        add(body, u"front_weight_pct"_s, u"Front weight"_s, F::Whole, u"The share of the weight on the front wheels."_s, {}, u"%"_s, 1, 99);
        add(body, u"length_mm"_s, u"Length"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"width_mm"_s, u"Width"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"height_mm"_s, u"Height"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"wheelbase_mm"_s, u"Wheelbase"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"front_track_mm"_s, u"Front track"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"rear_track_mm"_s, u"Rear track"_s, F::Whole, {}, {}, u"mm"_s, 0, 65535);
        add(body, u"ride_height_mm"_s, u"Ride height"_s, F::Whole, {}, {}, u"mm"_s, 0, 1000);
        add(body, u"cd"_s, u"Drag coefficient"_s, F::Number, u"Lower is more slippery; road cars are around 0.3 to 0.4."_s, {}, u"Cd"_s, 0, 2.55);
        add(body, u"frontal_area_m2"_s, u"Frontal area"_s, F::Number, {}, {}, u"m²"_s, 0, 20);
        add(body, u"scale_suspension"_s, u"Scale suspension"_s, F::YesNo, u"Springs, dampers and bars follow this car's weight."_s);
        add(body, u"scale_brakes"_s, u"Scale brakes"_s, F::YesNo, u"Brake torque follows this car's weight."_s);

        add(model, u"file"_s, u"Body model"_s, F::Text, u"The car's own body: a .glb file inside the mod."_s);
        add(model, u"wheel"_s, u"Wheels"_s, F::Text, u"The label of a wheel of the disc or of a wheel mod."_s);
        add(model, u"lower_mm"_s, u"Lower the body by"_s, F::Number, u"Moves the body over its wheels; negative raises it."_s, {}, u"mm"_s, -1000, 1000);
        for (const QString &key : {u"menu"_s, u"day"_s, u"eve"_s, u"night"_s})
            add(model, key, u"Body model, "_s + (key == u"menu"_s ? u"menus"_s : key == u"eve"_s ? u"evening"_s : key), F::Text,
                u"Another .glb file for this view, if the car has one."_s);
        // GT4 Revisited (since 2026-12-16) and SpecII (after 1.0.0-rc2); GT3 Revisited reads neither.
        if (!gt3)
            add(model, u"exhaust"_s, u"Exhaust ends"_s, F::Text,
                u"Where the exhaust flames come out: x y z in the body's frame (metres), optionally followed by the way the flame "
                u"points (dx dy dz; straight back without it). Up to 16, separated by commas, such as 0.4 0.3 -2.1, -0.4 0.3 -2.1. "
                u"Only a body of the mod's own reads it."_s);
        if (specii) {
            add(model, u"driver"_s, u"Driver figure"_s, F::Choice,
                u"no leaves the driver figure out, in races and replays. left, center or right seats the driver there in a body of the mod's own."_s,
                {u"yes"_s, u"no"_s, u"left"_s, u"center"_s, u"right"_s});
            add(model, u"wheel_front"_s, u"Front wheels"_s, F::Text, u"The label of the front wheels, when they differ from the rear ones."_s);
            add(model, u"wheel_rear"_s, u"Rear wheels"_s, F::Text, u"The label of the rear wheels."_s);
            for (const auto &[key, label] : {std::pair{u"tire"_s, u"Tire"_s}, {u"tire_front"_s, u"Front tire"_s}, {u"tire_rear"_s, u"Rear tire"_s},
                     {u"tire_blur"_s, u"Tire, turning"_s}, {u"tire_blur_front"_s, u"Front tire, turning"_s}, {u"tire_blur_rear"_s, u"Rear tire, turning"_s}})
                add(model, key, label + u" picture"_s, F::Text, u"A tire side picture inside the mod."_s);
            add(model, u"wing"_s, u"Wing"_s, F::Text, u"Where a wing from GT Auto is fitted: x y z and its width, in metres."_s);
            add(car, u"allow_wing"_s, u"Wing at GT Auto"_s, F::YesNo, u"Whether GT Auto can change the car's wing."_s);
            add(car, u"engine_fits_donor"_s, u"Engine upgrades from"_s, F::Donor,
                u"Another car of the disc whose naturally aspirated, turbo, supercharger and intercooler upgrades the tune shop sells for this one."_s);
            const QString parts = u"parts"_s, sounds = u"sounds"_s, smoke = u"exhaust_smoke"_s;
            const QString items = u"Parts by name, such as tbk_1 or tir_s2; tbk_* is every one of a kind."_s;
            add(parts, u"stock"_s, u"Fitted from new"_s, F::Text, items);
            add(parts, u"shop"_s, u"Sold by the tune shop"_s, F::Text, items + u" all and none work too."_s);
            add(parts, u"not_sold"_s, u"Not sold"_s, F::Text, items);
            add(parts, u"donor"_s, u"Parts from"_s, F::Donor, u"A car of the disc that lends the parts the donor car lacks."_s);
            for (const auto &[key, label] : {std::pair{u"engine"_s, u"Engine"_s}, {u"exhaust"_s, u"Exhaust"_s}, {u"exhaust_1"_s, u"Sports exhaust"_s},
                     {u"exhaust_2"_s, u"Semi-racing exhaust"_s}, {u"exhaust_3"_s, u"Racing exhaust"_s}, {u"turbo"_s, u"Turbo"_s},
                     {u"blow_off"_s, u"Blow-off valve"_s}, {u"gear_whine"_s, u"Gear whine"_s}, {u"backfire"_s, u"Backfire"_s}, {u"backfire_2"_s, u"Second backfire"_s}})
                add(sounds, key, label + u" sound"_s, F::Text, u"A sound file inside the mod."_s);
            add(smoke, u"color"_s, u"Smoke color"_s, F::Text, u"black, gray, white or a color such as #303030."_s);
            add(smoke, u"amount"_s, u"Smoke amount"_s, F::Text, u"From 0 to 4."_s);
            add(smoke, u"idle"_s, u"Smoke at idle"_s, F::Text, u"From 0 to 1."_s);
            add(smoke, u"size"_s, u"Smoke size"_s, F::Text, u"From 0.25 to 3."_s);
            add(smoke, u"rpm"_s, u"Smoke by engine speed"_s, F::Text, u"rpm:percent points, such as 1500:25 3000:80."_s);
        }

        add(dealer, u"for_sale"_s, u"For sale"_s, F::YesNo, u"Sold at its maker's dealer."_s);
        if (!gt3)
            add(dealer, u"list"_s, u"Sold among"_s, F::Choice, u"The dealer's list that has the car."_s, specii ? QStringList{u"new"_s, u"legendary"_s, u"legend"_s, u"classic"_s, u"both"_s} : QStringList{u"new"_s, u"legendary"_s, u"both"_s});
        add(dealer, u"description"_s, u"Description"_s, F::Text, u"The text on the dealer's page."_s);
        add(dealer, u"picture"_s, u"Picture"_s, F::Text, u"A 640x448 picture inside the mod."_s);
        add(dealer, u"thumb"_s, u"Thumbnail"_s, F::Text, u"A 51x27 picture inside the mod."_s);
        add(dealer, u"logo"_s, u"Name artwork"_s, F::Text, u"A 256x80 picture inside the mod."_s);
        if (specii) {
            add(dealer, u"kit_of"_s, u"Body kit of"_s, F::Text, u"The label of the car this one is a body kit of."_s);
            add(dealer, u"kit"_s, u"Kit name"_s, F::Text, u"The kit's name in the dealer's kit bar."_s);
        }
        if (gt3) {
            add(arcade, u"class"_s, u"Arcade class"_s, F::Choice, u"auto ranks the car by its power and weight."_s,
                {u"auto"_s, u"c"_s, u"b"_s, u"a"_s, u"s"_s, u"dirt"_s, u"none"_s});
            add(arcade, u"race_variant"_s, u"Arcade race"_s, F::Choice, u"The class's race for stronger (0) or weaker (1) cars."_s, {u"auto"_s, u"0"_s, u"1"_s});
            add(arcade, u"level"_s, u"Arcade unlock level"_s, F::Whole, u"0 is always open."_s, {}, {}, 0, 12);
            add(sound, u"whine_order"_s, u"Motor pitch"_s, F::Number, u"Electric cars: the motor sound's pitch."_s, {}, {}, 0, 20);
            add(sound, u"whine_level"_s, u"Motor volume"_s, F::Number, u"Electric cars."_s, {}, {}, 0, 10);
            add(sound, u"inverter_level"_s, u"Inverter volume"_s, F::Number, u"Electric cars."_s, {}, {}, 0, 10);
        }
        return f;
    };
    static const QList<CarField> gt3 = build(true, false), gt4 = build(false, false), specii = build(false, true);
    // Tourist Trophy: R-Spec's bikes have GT4 Revisited's fields, less the ones a bike has no use for.
    static const QList<CarField> bikes = [] {
        QList<CarField> f;
        for (CarField field : gt4) {
            if (QStringList{u"drive"_s, u"front_torque_pct"_s, u"type"_s, u"exhaust"_s, u"wheel"_s, u"list"_s}.contains(field.key))
                continue;
            if (field.key == u"weight_kg"_s)
                field.least = 40;
            f.append(field);
        }
        f.append({u"powertrain"_s, u"cc"_s, u"Displacement class"_s, CarField::Whole, {}, u"cc"_s, {}, 1, 65535});
        f.append({u"drivetrain"_s, u"primary"_s, u"Primary reduction"_s, CarField::Number, {}, {}, {}, 0.1, 32});
        return f;
    }();
    return game == u"gt3r"_s ? gt3 : game == u"tt-rspec"_s ? bikes : game == u"specii"_s ? specii : gt4;
}

QString sectionTitle(const QString &section)
{
    static const QHash<QString, QString> titles{{u"car"_s, u"Car"_s}, {u"powertrain"_s, u"Engine"_s}, {u"drivetrain"_s, u"Drivetrain and gearbox"_s},
        {u"tires"_s, u"Tires"_s}, {u"body"_s, u"Body and weight"_s}, {u"model"_s, u"Model files"_s}, {u"dealer"_s, u"Dealer"_s},
        {u"arcade"_s, u"Arcade mode"_s}, {u"sound"_s, u"Motor sound"_s}, {u"paints"_s, u"Paints"_s}, {u"lamps"_s, u"Lamps"_s},
        {u"reference"_s, u"Real-world figures"_s}, {u"parts"_s, u"Tuning parts"_s}, {u"sounds"_s, u"Sounds"_s}, {u"exhaust_smoke"_s, u"Exhaust smoke"_s}};
    return titles.value(section, u'[' + section + u']');
}

QString CarSpec::title() const
{
    QString text = name.isEmpty() ? label : name;
    if (!maker.isEmpty() && maker != u"-"_s && !text.startsWith(maker, Qt::CaseInsensitive))
        text = maker + u' ' + text;
    if (year > 0 && !text.contains(QString::number(year)) && !text.contains(u'`'))
        text += u" ("_s + QString::number(year) + u')';
    return text;
}

QString CarSpec::engineText() const
{
    QStringList parts;
    for (const QString &key : {u"powertrain.layout"_s, u"powertrain.aspiration"_s, u"powertrain.displacement"_s})
        if (const QString v = value(key); !v.isEmpty() && !v.startsWith(u'-'))
            parts.append(v);
    double power = value(u"powertrain.rated_kw"_s).toDouble() * 1.35962;
    if (power <= 0)
        power = peakPower(value(u"powertrain.curve"_s), value(u"powertrain.output_pct"_s).toDouble());
    if (power > 0)
        parts.append(u"%1 PS"_s.arg(std::lround(power)));
    return parts.join(u" · "_s);
}

QList<CarSpec> parseCarSpecs(const QString &output)
{
    QList<CarSpec> cars;
    for (const QString &line : output.split(u'\n', Qt::SkipEmptyParts)) {
        if (line.startsWith(u'#'))
            continue;
        const QStringList fields = line.trimmed().split(u'\t');
        if (fields.size() < 5 || !validLabel(fields[0]))
            continue;
        CarSpec car{fields[0], fields[1], fields[2], fields[3].toInt(), {}};
        for (const QString &field : fields.mid(4))
            if (const qsizetype equals = field.indexOf(u'='); equals > 0)
                car.values.insert(field.left(equals), field.mid(equals + 1));
        cars.append(car);
    }
    std::sort(cars.begin(), cars.end(), [](const CarSpec &a, const CarSpec &b) { return a.title().compare(b.title(), Qt::CaseInsensitive) < 0; });
    return cars;
}

CarSpec resolveCar(const CarFile &file, const CarSpec *donor)
{
    CarSpec car;
    if (donor)
        car.values = donor->values;
    car.label = file.value(u"car"_s, u"label"_s);
    car.name = file.value(u"car"_s, u"name"_s);
    car.maker = file.value(u"car"_s, u"maker"_s);
    car.year = file.value(u"car"_s, u"year"_s).toInt();
    const QString engine = u"powertrain"_s;
    double power = file.value(engine, u"power_kw"_s).toDouble();
    if (power <= 0)
        power = file.value(engine, u"power_hp"_s).toDouble() * 0.7457;
    if (power <= 0)
        power = file.value(engine, u"power_ps"_s).toDouble() * 0.73549875;
    if (file.has(engine, u"curve"_s)) {
        // A curve of its own: the donor's figures, factor and limit go with the donor's curve.
        for (const QString &key : {u"rated_kw"_s, u"torque_nm"_s, u"output_pct"_s, u"max_rpm"_s})
            car.values.remove(engine + u'.' + key);
        if (!file.has(engine, u"rated_kw"_s) && power > 0)
            car.values.insert(u"powertrain.rated_kw"_s, trimNumber(power, 2));
    } else if (power > 0) {
        auto curve = parseCurve(car.value(u"powertrain.curve"_s));
        const double own = peakPower(car.value(u"powertrain.curve"_s), 100) / 1.35962;
        if (own > 0) {
            for (auto &point : curve)
                point.second *= power / own;
            car.values.insert(u"powertrain.curve"_s, formatCurve(curve));
            car.values.insert(u"powertrain.output_pct"_s, u"100"_s);
            car.values.insert(u"powertrain.rated_kw"_s, trimNumber(power, 2));
            car.values.remove(u"powertrain.torque_nm"_s);
        }
    }
    if (file.has(u"tires"_s, u"size"_s))
        for (const QString &key : {u"tires.front"_s, u"tires.rear"_s})
            car.values.insert(key, file.value(u"tires"_s, u"size"_s));
    for (const CarField &field : carFields(u"gt3r"_s) + carFields(u"gt4r"_s))
        if (const QString v = file.value(field.section, field.key); !v.isEmpty() && field.section != u"model"_s && field.key != u"power_kw"_s)
            car.values.insert(field.section + u'.' + field.key, v);
    return car;
}

bool usesRecords(const CarFile &file, const QString &game)
{
    return file.has(u"car"_s, u"records"_s) && (game == u"gt3r"_s || !file.has(u"car"_s, u"donor"_s));
}

bool hasPart(const CarSpec &from, CarPart part)
{
    const bool electric = from.value(u"powertrain.type"_s).compare("electric"_L1, Qt::CaseInsensitive) == 0;
    switch (part) {
    case CarPart::Engine: return !electric && parseCurve(from.value(u"powertrain.curve"_s)).size() >= 2;
    case CarPart::Sound: return !electric && from.value(u"powertrain.sound_id"_s).toInt() > 0;
    case CarPart::Drive: return !from.value(u"drivetrain.drive"_s).isEmpty();
    case CarPart::Gearbox: return !electric && words(from.value(u"drivetrain.gears"_s)).size() > 1;
    case CarPart::Tires: return !from.value(u"tires.front"_s).isEmpty() && !from.value(u"tires.rear"_s).isEmpty();
    case CarPart::Body: return from.value(u"body.weight_kg"_s).toInt() > 0;
    }
    return false;
}

void applyPart(CarFile &file, CarPart part, const CarSpec &from)
{
    const PartKeys own = partKeys(part);
    const bool awd = from.value(u"drivetrain.drive"_s).compare("AWD"_L1, Qt::CaseInsensitive) == 0 ||
        from.value(u"drivetrain.drive"_s).compare("4WD"_L1, Qt::CaseInsensitive) == 0;
    for (const QString &key : own.keys) {
        QString value = from.value(own.section + u'.' + key);
        if (key == u"front_torque_pct"_s && !awd)
            value.clear();
        // Set where it was, so the line keeps its place and comment.
        file.set(own.section, key, value);
    }
}

void scaleEngine(CarFile &file, const CarSpec &stock, double factor)
{
    if (std::abs(factor - 1) < 0.0005 || !hasPart(stock, CarPart::Engine))
        return;
    CarSpec engine = stock;
    auto curve = parseCurve(engine.value(u"powertrain.curve"_s));
    for (auto &point : curve)
        point.second *= factor;
    engine.values.insert(u"powertrain.curve"_s, formatCurve(curve));
    for (const QString &key : {u"powertrain.rated_kw"_s, u"powertrain.torque_nm"_s})
        if (const double v = engine.value(key).toDouble(); v > 0)
            engine.values.insert(key, trimNumber(v * factor, 2));
    applyPart(file, CarPart::Engine, engine);
}

void scaleWeight(CarFile &file, const CarSpec &stock, double factor)
{
    const double weight = stock.value(u"body.weight_kg"_s).toDouble();
    if (weight > 0 && std::abs(factor - 1) >= 0.0005)
        file.set(u"body"_s, u"weight_kg"_s, QString::number(std::max(100L, std::lround(weight * factor))));
}

QList<QPair<double, double>> parseCurve(const QString &text, bool *ok)
{
    QList<QPair<double, double>> curve;
    bool good = true;
    for (const QString &word : words(text)) {
        bool a = false, b = false;
        const qsizetype colon = word.indexOf(u':');
        const double rpm = word.left(colon).toDouble(&a), nm = word.mid(colon + 1).toDouble(&b);
        if (colon < 0 || !a || !b || rpm < 0 || nm < 0 || !std::isfinite(rpm) || !std::isfinite(nm)) {
            good = false;
            continue;
        }
        curve.append({rpm, nm});
    }
    std::sort(curve.begin(), curve.end());
    if (ok)
        *ok = good;
    return curve;
}

QString formatCurve(const QList<QPair<double, double>> &curve)
{
    QStringList points;
    for (const auto &[rpm, nm] : curve)
        points.append(trimNumber(rpm, 0) + u':' + trimNumber(nm, 1));
    return points.join(u' ');
}

double peakPower(const QString &curve, double outputPercent)
{
    double peak = 0;
    for (const auto &[rpm, nm] : parseCurve(curve))
        peak = std::max(peak, nm * rpm / 9549.3 * 1.35962);
    return peak * (outputPercent > 0 ? outputPercent : 100) / 100;
}

QStringList carProblems(const CarFile &file, const QString &game, QStringList *warnings)
{
    // A bike's file is a car's with [bike] for [car].
    if (game == u"tt-rspec"_s && !file.entries(u"bike"_s).isEmpty()) {
        CarFile bike = file;
        for (const auto &[key, value] : file.entries(u"bike"_s))
            bike.set(u"car"_s, key, value);
        bike.removeSection(u"bike"_s);
        return carProblems(bike, game, warnings);
    }
    QStringList out;
    const bool gt3 = game == u"gt3r"_s;
    const auto warn = [warnings](const QString &text) {
        if (warnings)
            warnings->append(text);
    };
    const QString car = u"car"_s;
    if (!validLabel(file.value(car, u"label"_s)))
        out.append(u"Label: use 1 to 40 characters of a-z, 0-9 and _."_s);
    if (file.value(car, u"name"_s).isEmpty())
        out.append(game == u"tt-rspec"_s ? u"Name: the bike needs one."_s : u"Name: the car needs one."_s);
    const bool records = usesRecords(file, game);
    if (file.value(car, u"donor"_s).isEmpty() && (!gt3 || !records))
        out.append(game == u"tt-rspec"_s ? u"Donor: name a bike of the disc."_s : u"Donor car: choose a car of the disc."_s);
    else if (file.value(car, u"donor"_s) == file.value(car, u"label"_s) && !file.has(car, u"records"_s))
        out.append(game == u"tt-rspec"_s ? u"Donor: it must be another bike."_s : u"Donor car: it must be another car."_s);
    for (const CarField &field : carFields(game)) {
        const QString v = file.value(field.section, field.key);
        if (v.isEmpty())
            continue;
        switch (field.kind) {
        case CarField::Number:
        case CarField::Whole: {
            bool ok = false;
            const double n = v.toDouble(&ok);
            if (!ok)
                out.append(u"%1: \"%2\" is not a number."_s.arg(field.label, v));
            else if (field.most > field.least && (n < field.least || n > field.most)) {
                const QString range = u"%1: from %2 to %3."_s.arg(field.label, trimNumber(field.least, 2), trimNumber(field.most, 2));
                // GT4's games leave a car out for these alone, and bring any other figure into its range.
                static const QSet<QString> strict{u"weight_kg"_s, u"front_weight_pct"_s, u"max_rpm"_s};
                if (gt3 || strict.contains(field.key))
                    out.append(range);
                else if (field.key != u"front_torque_pct"_s || QStringList{u"awd"_s, u"4wd"_s}.contains(file.value(field.section, u"drive"_s).toLower()))
                    warn(range + u" The game uses the nearest."_s); // (the torque share is all-wheel drive's only)
            }
            break;
        }
        case CarField::Choice: {
            QString value = v.toLower();
            // Other spellings the games take.
            if (field.key == u"drive"_s && value == u"4wd"_s)
                value = u"awd"_s;
            if (field.key == u"type"_s && value == u"combustion"_s)
                value = u"engine"_s;
            if (field.key.startsWith("driver"_L1) && value == u"centre"_s)
                value = u"center"_s;
            if (field.key == u"category"_s && !gt3 && (value == u"production"_s || value == u"race"_s))
                break;
            if (field.key == u"category"_s && (gt3 || value == u"rally"_s)) {
                if (!field.choices.contains(value))
                    warn(u"Category: %1 does not know \"%2\"."_s.arg(gt3 ? u"GT3"_s : game == u"tt-rspec"_s ? u"Tourist Trophy"_s : u"GT4"_s, v));
                break;
            }
            if (field.section == u"model"_s && field.key == u"driver"_s) {
                // (the game takes any other word as yes)
                if (!QStringList{u"yes"_s, u"no"_s, u"left"_s, u"center"_s, u"right"_s, u"true"_s, u"false"_s, u"on"_s, u"off"_s, u"1"_s, u"0"_s}.contains(value))
                    warn(u"%1: choose %2."_s.arg(field.label, field.choices.join(u", "_s)));
                break;
            }
            if (!field.choices.contains(value, Qt::CaseInsensitive))
                out.append(u"%1: choose %2."_s.arg(field.label, field.choices.join(u", "_s)));
            break;
        }
        case CarField::Sound: {
            bool ok = false;
            const int n = v.toInt(&ok);
            if (!ok || n < 0 || n > 65535)
                out.append(u"Engine sound: a sound bank's number, from 1 to 65535."_s);
            break;
        }
        case CarField::Curve: {
            bool ok = false;
            const auto curve = parseCurve(v, &ok);
            QSet<int> speeds;
            for (const auto &point : curve)
                speeds.insert(int(std::lround(point.first / 100)));
            const int most = gt3 ? 16 : 24;
            if (!ok)
                out.append(u"Torque curve: write points as rpm:Nm, such as 1000:120 2000:150."_s);
            else if (speeds.size() < 2)
                out.append(u"Torque curve: it needs two points at least 100 rpm apart."_s);
            else if (curve.size() > most)
                out.append(u"Torque curve: at most %1 points."_s.arg(most));
            else if (curve.last().first > 25500)
                out.append(u"Torque curve: at most 25500 rpm."_s);
            else if (speeds.size() != curve.size())
                warn(u"Torque curve: of points less than 100 rpm apart, the game keeps one."_s);
            break;
        }
        case CarField::Gears: {
            const QStringList gears = words(v);
            const int most = gt3 ? 7 : 11;
            bool good = !gears.isEmpty();
            for (const QString &gear : gears) {
                bool ok = false;
                const double n = gear.toDouble(&ok);
                good = good && ok && n > 0 && n <= (gt3 ? 32 : 65);
            }
            const bool electric = file.value(u"powertrain"_s, u"type"_s).compare("electric"_L1, Qt::CaseInsensitive) == 0;
            if (!good)
                out.append(u"Gear ratios: write numbers above 0, such as 3.2 2.1 1.5."_s);
            else if (gears.size() > most)
                out.append(u"Gear ratios: at most %1."_s.arg(most));
            else if (gt3 && electric && gears.size() > 1)
                out.append(u"Gear ratios: an electric car has one."_s);
            break;
        }
        case CarField::Tire:
            if (!tireSize(v, game))
                out.append(u"%1: a size such as 225/45R17, width and aspect in steps of 5."_s.arg(field.label));
            break;
        case CarField::Text:
            if (field.section == u"model"_s && field.key == u"exhaust"_s) {
                const QStringList ends = v.split(game == u"specii"_s ? QRegularExpression(u"[,;]"_s) : QRegularExpression(u","_s));
                bool good = ends.size() <= 16;
                for (const QString &end : ends) {
                    const QStringList n = words(end);
                    if (n.isEmpty() && ends.size() > 1 && game == u"specii"_s)
                        continue;
                    good = good && (n.size() == 3 || n.size() == 6);
                    for (const QString &x : n) {
                        bool ok = false;
                        x.toDouble(&ok);
                        good = good && ok;
                    }
                }
                if (!good)
                    out.append(u"Exhaust ends: x y z (or x y z dx dy dz) for each, separated by commas, at most 16."_s);
                break;
            }
            if (field.section == u"model"_s || field.key == u"picture"_s || field.key == u"thumb"_s || field.key == u"logo"_s)
                if (!field.key.startsWith("wheel"_L1) && field.key != u"wing"_s && field.key != u"lower_mm"_s && (v.startsWith(u'/') || v.contains(".."_L1)))
                    out.append(u"%1: a file inside the mod."_s.arg(field.label));
            break;
        default:
            break;
        }
    }
    if (gt3 && file.value(u"powertrain"_s, u"type"_s).compare("electric"_L1, Qt::CaseInsensitive) == 0) {
        const bool curve = file.has(u"powertrain"_s, u"curve"_s);
        if (!file.has(u"powertrain"_s, u"max_rpm"_s) || (!curve && (!file.has(u"powertrain"_s, u"torque_nm"_s) ||
                (!file.has(u"powertrain"_s, u"power_kw"_s) && !file.has(u"powertrain"_s, u"power_hp"_s)))))
            out.append(u"An electric car needs a rev limit, with power and torque or a torque curve."_s);
    }
    static const QRegularExpression color(u"^#?[0-9a-fA-F]{6}$"_s);
    for (const auto &[name, value] : file.entries(u"paints"_s))
        if (!color.match(value).hasMatch())
            out.append(u"Paint \"%1\": a color such as #C8102E."_s.arg(name));
    if (game == u"specii"_s)
        out.append(rspecCarProblems(file, warnings));
    else if (game == u"tt-rspec"_s)
        out.append(bikeProblems(file, warnings));
    return out;
}

QString labelFrom(const QString &name)
{
    QString out;
    for (const QChar &c : name.normalized(QString::NormalizationForm_KD).toLower()) {
        if ((c >= u'a' && c <= u'z') || (c >= u'0' && c <= u'9'))
            out += c;
        else if (c.category() != QChar::Mark_NonSpacing && !out.isEmpty() && !out.endsWith(u'_'))
            out += u'_';
    }
    out.truncate(40);
    while (out.endsWith(u'_'))
        out.chop(1);
    return out;
}

bool validLabel(const QString &label)
{
    static const QRegularExpression pattern(u"^[a-z0-9_]{1,40}$"_s);
    return pattern.match(label).hasMatch();
}
