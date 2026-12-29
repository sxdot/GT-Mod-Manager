#include "modrules.h"

#include <QHash>
#include <QMap>
#include <QRegularExpression>
#include <QSet>

#include <cmath>
#include <optional>

using namespace Qt::StringLiterals;

namespace {
QStringList words(const QString &text)
{
    static const QRegularExpression gap(u"[ ,\\t]+"_s);
    return text.split(gap, Qt::SkipEmptyParts);
}

std::optional<double> number(const QString &text)
{
    bool ok = false;
    const double n = text.trimmed().toDouble(&ok);
    return ok && std::isfinite(n) ? std::optional<double>(n) : std::nullopt;
}

bool insideMod(const QString &path)
{
    return !path.startsWith(u'/') && !path.contains(".."_L1) && !path.contains(u':') && !path.contains(u'\\');
}

struct Notes {
    QStringList errors;
    QStringList *warnings;
    void warn(const QString &text)
    {
        if (warnings)
            warnings->append(text);
    }
    // Keys of a section that the game does not know.
    void unknown(const CarFile &file, const QString &section, const QStringList &known)
    {
        for (const auto &[key, value] : file.entries(section))
            if (!known.contains(key, Qt::CaseInsensitive))
                warn(u"[%1] %2: the game has no such setting and ignores it."_s.arg(section, key));
    }
    void range(const CarFile &file, const QString &section, const QString &key, double least, double most, bool fatal)
    {
        const QString v = file.value(section, key);
        if (v.isEmpty())
            return;
        const auto n = number(v);
        if (n && *n >= least && *n <= most)
            return;
        const QString text = u"[%1] %2: a number from %3 to %4, not \"%5\"."_s.arg(section, key).arg(least).arg(most).arg(v);
        if (fatal)
            errors.append(text);
        else
            warn(text);
    }
    void choice(const CarFile &file, const QString &section, const QString &key, const QStringList &choices, bool fatal)
    {
        const QString v = file.value(section, key);
        if (v.isEmpty() || choices.contains(v, Qt::CaseInsensitive))
            return;
        const QString text = u"[%1] %2: %3, not \"%4\"."_s.arg(section, key, choices.join(u", "_s), v);
        if (fatal)
            errors.append(text);
        else
            warn(text);
    }
};

const QSet<QString> &partItems()
{
    static const QSet<QString> items{u"bkt_racing"_s, u"bbl_on"_s, u"sus_sports"_s, u"sus_semi_racing"_s, u"sus_racing"_s, u"sus_original"_s,
        u"sms_on"_s, u"tcs_on"_s, u"wtr_1"_s, u"wtr_2"_s, u"wtr_3"_s, u"tms_close"_s, u"tms_super_close"_s, u"tms_variable"_s, u"nat_1"_s,
        u"nat_2"_s, u"nat_3"_s, u"tbk_1"_s, u"tbk_2"_s, u"tbk_3"_s, u"tbk_4"_s, u"tbk_5"_s, u"ptp_on"_s, u"egb_on"_s, u"dsp_on"_s, u"cpu_on"_s,
        u"icl_sports"_s, u"icl_racing_big"_s, u"muf_sports"_s, u"muf_semi_racing"_s, u"muf_racing"_s, u"clt_high"_s, u"clt_twin"_s,
        u"clt_triple"_s, u"fly_light"_s, u"fly_cr_mo"_s, u"fly_light_cr_mo"_s, u"prp_on"_s, u"lsd_1"_s, u"lsd_15"_s, u"lsd_2"_s,
        u"lsd_variable"_s, u"lsd_ayc"_s, u"tir_sports"_s, u"tir_super_hard"_s, u"tir_hard"_s, u"tir_medium_hard"_s, u"tir_medium"_s,
        u"tir_medium_soft"_s, u"tir_soft"_s, u"tir_super_soft"_s, u"tir_dirt"_s, u"tir_n1"_s, u"tir_n2"_s, u"tir_n3"_s, u"tir_s1"_s,
        u"tir_s2"_s, u"tir_s3"_s, u"tir_r1"_s, u"tir_r2"_s, u"tir_r3"_s, u"tir_r4"_s, u"tir_r5"_s, u"tir_snow"_s, u"vcd_on"_s, u"nos_on"_s,
        u"spc_on"_s, u"rig_on"_s};
    return items;
}

// One part, or several: nat_* (every one of a kind), nat_stock, and tir_s* (a start of names that end in a number).
enum class Part { None, One, Standard, Several };
Part partPick(const QString &item)
{
    if (partItems().contains(item))
        return Part::One;
    const qsizetype at = item.indexOf(u'_');
    if (at < 0)
        return Part::None;
    const QString what = item.mid(at + 1), start = item.endsWith(u'*') ? item.chopped(1) : item.left(at + 1);
    for (const QString &known : partItems()) {
        if (!known.startsWith(start))
            continue;
        if (what == u"stock"_s)
            return Part::Standard;
        if (what == u"*"_s)
            return Part::Several;
        if (item.endsWith(u'*')) {
            bool digits = false;
            known.mid(start.size()).toUInt(&digits);
            if (digits)
                return Part::Several;
        }
    }
    return Part::None;
}

// The sections whose keys are the author's own names, or that another reader checks.
bool freeSection(const QString &section)
{
    return section == u"paints"_s || section == u"lamps"_s || section == u"reference"_s || section == u"arcade"_s || section == u"sound"_s ||
        section == u"parts.prices"_s || section.startsWith(u"material."_s) || section.startsWith(u"raw."_s);
}

void checkRaw(const CarFile &file, Notes &notes)
{
    static const QStringList tables{u"brake"_s, u"brakecontroller"_s, u"suspension"_s, u"chassis"_s, u"racingmodify"_s, u"steer"_s,
        u"drivetrain"_s, u"gear"_s, u"engine"_s, u"lsd"_s, u"fronttire"_s, u"reartire"_s};
    static const QRegularExpression offset(u"^(0x[0-9a-f]+|[0-9]+)(:(u8|u16|u32|f32))?$"_s, QRegularExpression::CaseInsensitiveOption);
    for (const QString &section : file.sections()) {
        if (!section.startsWith(u"raw."_s))
            continue;
        const QString table = section.section(u'.', 1, 1);
        if (!tables.contains(table)) {
            notes.errors.append(u"[%1]: not a table of the car's own rows (%2)."_s.arg(section, tables.join(u", "_s).toUpper()));
            continue;
        }
        for (const auto &[key, value] : file.entries(section)) {
            bool whole = false;
            value.toLongLong(&whole, 0);
            if (!offset.match(key).hasMatch() || (!whole && !number(value)))
                notes.errors.append(u"[%1] %2 = %3: write 0x1D = 12, or 0x1D:u16 = 12."_s.arg(section, key, value));
        }
    }
}

// Colors of a paint chip: one to four of #RRGGBB.
bool chipColors(const QString &value)
{
    static const QRegularExpression color(u"^#?[0-9a-fA-F]{6}$"_s);
    const QStringList colors = words(value);
    return !colors.isEmpty() && colors.size() <= 4 && std::all_of(colors.cbegin(), colors.cend(), [](const QString &c) { return color.match(c).hasMatch(); });
}
}

QStringList rspecCarProblems(const CarFile &file, QStringList *warnings)
{
    Notes notes{{}, warnings};
    static const QHash<QString, QStringList> known{
        {u"car"_s, {u"label"_s, u"name"_s, u"maker"_s, u"donor"_s, u"model"_s, u"engine_fits_donor"_s, u"model_name"_s, u"records"_s, u"photos"_s,
            u"year"_s, u"price"_s, u"category"_s, u"allow_wing"_s, u"fit_body"_s, u"driver_side"_s}},
        {u"body"_s, {u"weight_kg"_s, u"length_mm"_s, u"width_mm"_s, u"height_mm"_s, u"wheelbase_mm"_s, u"front_track_mm"_s, u"rear_track_mm"_s,
            u"ride_height_mm"_s, u"front_weight_pct"_s, u"cd"_s, u"frontal_area_m2"_s, u"scale_suspension"_s, u"scale_brakes"_s}},
        {u"powertrain"_s, {u"type"_s, u"curve"_s, u"power_kw"_s, u"power_hp"_s, u"power_ps"_s, u"torque_nm"_s, u"torque_lbft"_s, u"rated_kw"_s,
            u"max_rpm"_s, u"idle_rpm"_s, u"base_rpm"_s, u"output_pct"_s, u"sound_id"_s, u"layout"_s, u"aspiration"_s, u"displacement"_s,
            u"regen_g"_s, u"regen_kw"_s, u"regen_torque_nm"_s, u"motor_inertia"_s}},
        {u"drivetrain"_s, {u"drive"_s, u"front_torque_pct"_s, u"gears"_s, u"final_drive"_s, u"reverse"_s}},
        {u"tires"_s, {u"size"_s, u"front"_s, u"rear"_s, u"grip_pct"_s}},
        {u"model"_s, {u"file"_s, u"menu"_s, u"race"_s, u"day"_s, u"eve"_s, u"night"_s, u"wheel"_s, u"wheel_front"_s, u"wheel_rear"_s, u"tire"_s,
            u"tire_front"_s, u"tire_rear"_s, u"tire_blur"_s, u"tire_blur_front"_s, u"tire_blur_rear"_s, u"lower_mm"_s, u"exhaust"_s, u"driver"_s, u"wing"_s}},
        {u"dealer"_s, {u"for_sale"_s, u"list"_s, u"description"_s, u"picture"_s, u"thumb"_s, u"logo"_s, u"picture_paint"_s, u"kit_of"_s, u"kit"_s}},
        {u"opponent"_s, {u"races"_s}},
        {u"parts"_s, {u"stock"_s, u"shop"_s, u"not_sold"_s, u"donor"_s}},
        {u"sounds"_s, {u"engine"_s, u"exhaust"_s, u"exhaust_1"_s, u"exhaust_2"_s, u"exhaust_3"_s, u"turbo"_s, u"blow_off"_s, u"gear_whine"_s,
            u"backfire"_s, u"backfire_2"_s}},
        {u"exhaust_smoke"_s, {u"color"_s, u"amount"_s, u"idle"_s, u"size"_s, u"rpm"_s}}};
    for (const QString &section : file.sections()) {
        if (const auto keys = known.constFind(section); keys != known.cend())
            notes.unknown(file, section, *keys);
        else if (!freeSection(section))
            notes.warn(u"[%1]: the game has no such section and ignores it."_s.arg(section));
    }
    if (const QString wing = file.value(u"model"_s, u"wing"_s); !wing.isEmpty()) {
        const QStringList n = words(wing);
        const bool good = n.size() == 4 && std::all_of(n.cbegin(), n.cend(), [](const QString &w) { return number(w).has_value(); });
        if (!good || !(*number(n[3]) > 0))
            notes.errors.append(u"[model] wing: four numbers, x y z and a width above 0."_s);
    }
    const bool ownBody = file.has(u"model"_s, u"file"_s) || file.has(u"model"_s, u"menu"_s) || file.has(u"model"_s, u"race"_s) ||
        file.has(u"model"_s, u"day"_s) || file.has(u"model"_s, u"eve"_s) || file.has(u"model"_s, u"night"_s);
    if (!ownBody && !file.entries(u"paints"_s).isEmpty())
        notes.warn(u"[paints]: only a body of the mod's own ([model] file) takes them."_s);
    static const QRegularExpression wheelLabel(u"^[a-z0-9_]{1,32}$"_s);
    for (const QString &key : {u"wheel"_s, u"wheel_front"_s, u"wheel_rear"_s})
        if (const QString v = file.value(u"model"_s, key); !v.isEmpty() && !wheelLabel.match(v).hasMatch())
            notes.warn(u"[model] %1 \"%2\": a wheel's label is 1 to 32 characters of a-z, 0-9 and _. The donor's wheels are kept."_s.arg(key, v));

    for (const QString &key : {u"stock"_s, u"shop"_s, u"not_sold"_s})
        for (const QString &item : words(file.value(u"parts"_s, key).toLower())) {
            if ((key != u"stock"_s && item == u"none"_s) || (key == u"shop"_s && item == u"all"_s))
                continue;
            const Part part = partPick(item);
            if (part == Part::None)
                notes.warn(u"[parts] %1: this game has no part \"%2\"."_s.arg(key, item));
            else if (part == Part::Several && key == u"stock"_s)
                notes.warn(u"[parts] stock: \"%1\" names no single part."_s.arg(item));
            else if (part == Part::Standard && key != u"stock"_s)
                notes.warn(u"[parts] %1: \"%2\" is always the car's own; only stock takes it."_s.arg(key, item));
        }
    for (const auto &[key, value] : file.entries(u"parts.prices"_s)) {
        const Part part = partPick(key.toLower());
        const auto n = number(value);
        const bool engine = key.startsWith("nat_"_L1, Qt::CaseInsensitive) || key.startsWith("tbk_"_L1, Qt::CaseInsensitive);
        const int most = engine ? 99999999 : 65535;
        if (part == Part::None)
            notes.warn(u"[parts.prices]: this game has no part \"%1\"."_s.arg(key));
        else if (part != Part::One)
            notes.warn(u"[parts.prices] %1: name one part the tune shop sells."_s.arg(key));
        else if (key.compare("rig_on"_L1, Qt::CaseInsensitive) == 0)
            notes.warn(u"[parts.prices] rig_on: its price is the game's own."_s);
        else if (!n)
            notes.errors.append(u"[parts.prices] %1: \"%2\" is not a number."_s.arg(key, value));
        else if (*n < 0 || *n > most)
            notes.warn(u"[parts.prices] %1: from 0 to %2."_s.arg(key).arg(most));
    }

    const QString smoke = u"exhaust_smoke"_s;
    notes.range(file, smoke, u"amount"_s, 0, 4, false);
    notes.range(file, smoke, u"idle"_s, 0, 1, false);
    notes.range(file, smoke, u"size"_s, 0.25, 3, false);
    if (const QString points = file.value(smoke, u"rpm"_s); !points.isEmpty()) {
        const QStringList list = words(points);
        bool good = !list.isEmpty() && list.size() <= 24;
        for (QString point : list) {
            if (point.endsWith(u'%'))
                point.chop(1);
            const auto rpm = number(point.section(u':', 0, 0)), percent = number(point.section(u':', 1));
            good = good && rpm && percent && *rpm >= 0 && *rpm <= 25000;
        }
        if (!good)
            notes.warn(u"[exhaust_smoke] rpm: up to 24 points of rpm:percent, such as 1500:25 3000:80 3400:100."_s);
    }
    if (const QString color = file.value(smoke, u"color"_s); !color.isEmpty()) {
        static const QRegularExpression hex(u"^#[0-9a-fA-F]{6}$"_s);
        const QStringList n = words(color);
        const bool three = n.size() == 3 && std::all_of(n.cbegin(), n.cend(), [](const QString &w) { return number(w).has_value(); });
        if (!QStringList{u"black"_s, u"gray"_s, u"grey"_s, u"white"_s}.contains(color.toLower()) && !hex.match(color).hasMatch() && !three)
            notes.warn(u"[exhaust_smoke] color: black, gray, white, #RRGGBB or three numbers from 0 to 1, not \"%1\"."_s.arg(color));
    }
    if (file.entries(u"paints"_s).size() > 64)
        notes.errors.append(u"[paints]: at most 64."_s);
    checkRaw(file, notes);
    return notes.errors;
}

QStringList bikeProblems(const CarFile &file, QStringList *warnings)
{
    Notes notes{{}, warnings};
    if (const auto gears = words(file.value(u"drivetrain"_s, u"gears"_s)); gears.size() == 1 || gears.size() > 6)
        notes.errors.append(u"Gear ratios: a bike has 2 to 6."_s);
    notes.unknown(file, u"car"_s, {u"label"_s, u"name"_s, u"maker"_s, u"donor"_s, u"model"_s, u"engine_fits_donor"_s, u"model_name"_s, u"records"_s,
        u"year"_s, u"price"_s, u"category"_s, u"allow_wing"_s, u"fit_body"_s, u"driver_side"_s});
    static const QStringList sections{u"car"_s, u"body"_s, u"powertrain"_s, u"drivetrain"_s, u"tires"_s, u"model"_s, u"dealer"_s,
        u"career"_s, u"rig"_s, u"opponent"_s, u"parts"_s, u"sounds"_s, u"exhaust_smoke"_s};
    for (const QString &section : file.sections())
        if (!sections.contains(section) && !freeSection(section))
            notes.warn(u"[%1]: the game has no such section and ignores it."_s.arg(section));
    notes.unknown(file, u"career"_s, {u"challenge"_s, u"course"_s, u"laps"_s});
    notes.range(file, u"career"_s, u"laps"_s, 1, 99, true);
    if (!file.value(u"car"_s, u"model"_s).isEmpty())
        notes.errors.append(u"[bike] model: a mod bike's body is its donor's or its own .glb ([model] file)."_s);

    static const QMap<QString, int> counts{{u"pivot"_s, 3}, {u"head"_s, 3}, {u"fork"_s, 3}, {u"front_axle"_s, 3}, {u"rear_axle"_s, 3},
        {u"front_tire"_s, 2}, {u"rear_tire"_s, 2}, {u"front_rim"_s, 1}, {u"rear_rim"_s, 1}, {u"steer_deg"_s, 1}, {u"stand"_s, 3}, {u"seat"_s, 3},
        {u"seat_back"_s, 3}, {u"passenger"_s, 3}, {u"grip"_s, 3}, {u"grip_axis"_s, 3}, {u"peg"_s, 3}};
    QMap<QString, QList<double>> rig;
    for (const auto &[name, value] : file.entries(u"rig"_s)) {
        const QString key = name.toLower();
        const int count = counts.value(key);
        if (!count) {
            notes.warn(u"[rig] %1: the game has no such place and ignores it."_s.arg(name));
            continue;
        }
        QList<double> n;
        for (const QString &word : words(value))
            if (const auto x = number(word); x && std::abs(*x) <= 100)
                n.append(*x);
        if (n.size() != count || words(value).size() != count)
            notes.errors.append(count == 1 ? u"[rig] %1: one number."_s.arg(name) : u"[rig] %1: %2 numbers."_s.arg(name).arg(count));
        else
            rig.insert(key, n);
    }
    const auto has = [&rig](const QString &key) { return rig.contains(key); };
    // A place written wrong is reported above; the rules between places need them all to be right.
    if (notes.errors.isEmpty()) {
        QStringList &out = notes.errors;
        if (!has(u"pivot"_s) && (!rig.isEmpty() || file.has(u"model"_s, u"file"_s)))
            out.append(u"[rig] pivot is needed for a body of the bike's own: every other place is measured from it."_s);
        if (has(u"head"_s) != has(u"fork"_s))
            out.append(u"[rig] head and fork are the two ends of the steering axis: give both or neither."_s);
        else if (has(u"head"_s) && rig[u"head"_s][1] - rig[u"fork"_s][1] < 0.05)
            out.append(u"[rig] head must be above fork."_s);
        if (has(u"grip"_s) && !has(u"head"_s))
            out.append(u"[rig] grip needs head and fork."_s);
        if (has(u"front_axle"_s) != has(u"rear_axle"_s))
            out.append(u"[rig] give both axles or neither."_s);
        else if (has(u"front_axle"_s) && rig[u"front_axle"_s][2] - rig[u"rear_axle"_s][2] < 0.5)
            out.append(u"[rig] the front axle must be ahead of the rear axle (the bike faces +z)."_s);
        if (has(u"rear_axle"_s) && has(u"pivot"_s) && rig[u"pivot"_s][2] - rig[u"rear_axle"_s][2] < 0.1)
            out.append(u"[rig] the pivot must be ahead of the rear axle."_s);
        for (const QString &tire : {u"front_tire"_s, u"rear_tire"_s})
            if (has(tire) && !(rig[tire][0] > 0.1 && rig[tire][0] < 0.6 && rig[tire][1] > 0.03 && rig[tire][1] < 0.4))
                out.append(u"[rig] %1: its radius and width in meters."_s.arg(tire));
        for (const QString &rim : {u"front_rim"_s, u"rear_rim"_s})
            if (has(rim) && !(rig[rim][0] > 0.05 && rig[rim][0] < 0.5))
                out.append(u"[rig] %1: its radius in meters."_s.arg(rim));
        if (has(u"steer_deg"_s) && !(rig[u"steer_deg"_s][0] > 0 && rig[u"steer_deg"_s][0] <= 60))
            out.append(u"[rig] steer_deg: from 1 to 60."_s);
        if (has(u"grip_axis"_s) && std::hypot(rig[u"grip_axis"_s][0], rig[u"grip_axis"_s][1], rig[u"grip_axis"_s][2]) <= 0.01)
            out.append(u"[rig] grip_axis has no direction."_s);
    }
    checkRaw(file, notes);
    return notes.errors;
}

QStringList courseProblems(const CarFile &file, const QString &label, bool hasOwnFile, const QString &game, QStringList *warnings)
{
    Notes notes{{}, warnings};
    const QString course = u"course"_s;
    if (!validLabel(label))
        notes.warn(u"The file's name is the course's label: use a-z, 0-9 and _."_s);
    const QString base = file.value(course, u"base"_s);
    if (file.has(course, u"base"_s) && base.isEmpty())
        notes.errors.append(u"[course] base is empty."_s);
    else if (!base.isEmpty() && hasOwnFile)
        notes.errors.append(u"[course] base is %1 and the mod has a course file of its own (files/crs/%2): keep one."_s.arg(base, label));
    else if (base.isEmpty() && !hasOwnFile)
        notes.errors.append(u"The course has no base and no course file: name a course with base, or put one at files/crs/%1."_s.arg(label));
    notes.choice(file, course, u"surface"_s, {u"tarmac"_s, u"dirt"_s, u"snow"_s}, true);
    if (const QString cars = file.value(course, u"cars"_s); !cars.isEmpty()) {
        bool ok = false;
        const int n = cars.toInt(&ok);
        if (!ok || n < 1 || n > 6)
            notes.errors.append(u"[course] cars: from 1 to 6, not \"%1\"."_s.arg(cars));
    }
    // (A course can be used in both games: each knows the other's pages.)
    notes.choice(file, course, u"category"_s, game == u"tt-rspec"_s ? QStringList{u"circuit"_s, u"city"_s, u"original"_s, u"road"_s, u"dirt"_s} :
        QStringList{u"circuit"_s, u"city"_s, u"road"_s, u"dirt"_s, u"original"_s}, false);
    notes.range(file, course, u"height"_s, 0, 9999, false);
    static const QStringList roles{u"scenery"_s, u"reflection_scenery"_s, u"road_reflection"_s, u"after_cars"_s, u"sky"_s, u"backdrop"_s,
        u"smoke"_s, u"road"_s, u"billboards"_s, u"environment"_s, u"ambience"_s, u"effects"_s};
    for (const auto &[key, value] : file.entries(u"parts"_s)) {
        if (!roles.contains(key, Qt::CaseInsensitive))
            notes.errors.append(u"[parts] has no part \"%1\" (%2)."_s.arg(key, roles.join(u", "_s)));
        else if (value.isEmpty())
            notes.errors.append(u"[parts] %1 is empty."_s.arg(key));
        else if (value == label)
            notes.errors.append(u"[parts] %1: a course cannot take parts of itself."_s.arg(key));
    }
    notes.choice(file, u"conditions"_s, u"road"_s, {u"wet"_s, u"dry"_s}, true);
    const QString surface = file.value(course, u"surface"_s).toLower();
    if (file.value(u"conditions"_s, u"road"_s).toLower() == u"wet"_s && (surface == u"dirt"_s || surface == u"snow"_s))
        notes.errors.append(u"[conditions] road = wet: a %1 course cannot be wet."_s.arg(surface));
    if (const QString rain = file.value(u"weather"_s, u"rain"_s).toLower(); !rain.isEmpty() &&
            !QStringList{u"off"_s, u"light"_s, u"heavy"_s}.contains(rain))
        notes.range(file, u"weather"_s, u"rain"_s, 0, 1, false);
    notes.range(file, u"weather"_s, u"darkness"_s, 0, 1, false);
    for (const auto &[key, value] : file.entries(u"pictures"_s)) {
        if (!QStringList{u"photo"_s, u"logo"_s, u"map"_s, u"thumb"_s}.contains(key, Qt::CaseInsensitive))
            notes.warn(u"[pictures] %1: the game has no such picture (photo, logo, map, thumb)."_s.arg(key));
        else if (!value.isEmpty() && (!insideMod(value) || !value.endsWith(".png"_L1, Qt::CaseInsensitive)))
            notes.warn(u"[pictures] %1: a PNG file of the mod, not \"%2\"."_s.arg(key, value));
    }
    return notes.errors;
}

QStringList eventProblems(const CarFile &file, QStringList *warnings)
{
    Notes notes{{}, warnings};
    const QStringList sections = file.sections();
    int races = 0;
    while (races < 10 && sections.contains(u"race%1"_s.arg(races + 1))) {
        const QString race = u"race%1"_s.arg(++races);
        if (file.value(race, u"course"_s).isEmpty())
            notes.errors.append(u"[%1] has no course."_s.arg(race));
        notes.range(file, race, u"time_limit"_s, 1, 1440, false);
        if (const QString place = file.value(race, u"place"_s).toLower(); !place.isEmpty() && place != u"last"_s)
            notes.range(file, race, u"place"_s, 1, 32, false);
    }
    if (!races)
        notes.errors.append(u"The event has no races ([race1] with a course)."_s);
    for (const QString &section : sections) {
        static const QRegularExpression race(u"^race(\\d+)$"_s);
        if (const auto match = race.match(section); match.hasMatch()) {
            if (match.captured(1).toInt() > races)
                notes.warn(u"[%1] is not raced: the races count from [race1] without a gap, at most 10."_s.arg(section));
        } else if (section.startsWith(u"tune:"_s)) {
            if (section.size() == 5 || file.value(section, u"car"_s).isEmpty())
                notes.warn(u"[%1] needs a name and a car."_s.arg(section));
        } else if (section != u"event"_s && section != u"entry"_s && section != u"field"_s) {
            notes.warn(u"[%1]: an event has no such section."_s.arg(section));
        }
    }
    if (const QString league = file.value(u"event"_s, u"league"_s).toLower(); league == u"dealer:"_s)
        notes.errors.append(u"[event] league = dealer:<key> needs a dealer's key."_s);
    notes.range(file, u"entry"_s, u"min_power"_s, 10, 2550, false);
    notes.range(file, u"entry"_s, u"max_weight"_s, 10, 2550, false);
    notes.range(file, u"entry"_s, u"max_length"_s, 100, 25500, false);
    if (words(file.value(u"event"_s, u"points"_s)).size() > 32)
        notes.warn(u"[event] points: at most 32 places."_s);
    if (file.value(u"event"_s, u"prize_cars"_s).split(u',', Qt::SkipEmptyParts).size() > 4)
        notes.warn(u"[event] prize_cars: at most 4 cars."_s);
    return notes.errors;
}

QStringList makerProblems(const CarFile &file, const QString &key, QStringList *warnings)
{
    Notes notes{{}, warnings};
    static const QRegularExpression valid(u"^[A-Za-z0-9_]+$"_s);
    if (!valid.match(key).hasMatch())
        notes.errors.append(u"The file's name is the maker's key: use letters, digits and _ only."_s);
    if (file.value(u"maker"_s, u"name"_s).isEmpty())
        notes.errors.append(u"[maker] needs a name."_s);
    const QString country = file.value(u"maker"_s, u"country"_s), region = file.value(u"maker"_s, u"region"_s);
    static const QStringList countries{u"JP"_s, u"US"_s, u"GB"_s, u"DE"_s, u"FR"_s, u"IT"_s, u"AU"_s, u"KR"_s, u"BE"_s, u"NL"_s, u"SE"_s, u"ES"_s};
    static const QStringList regions{u"jp"_s, u"us"_s, u"gr"_s, u"fr"_s, u"it"_s, u"uk"_s, u"bel"_s, u"aus"_s};
    if (country.isEmpty() && !regions.contains(region, Qt::CaseInsensitive))
        notes.errors.append(u"[maker] needs a country (%1)."_s.arg(countries.join(u", "_s)));
    else if (!country.isEmpty() && !countries.contains(country, Qt::CaseInsensitive))
        notes.errors.append(u"[maker] country %1 is not one of the game's (%2)."_s.arg(country, countries.join(u", "_s)));
    for (const QString &section : file.sections())
        if (section != u"maker"_s)
            notes.warn(u"[%1] is not read: a maker's file has [maker] only."_s.arg(section));
    return notes.errors;
}

QStringList hudProblems(const CarFile &file, QStringList *warnings)
{
    Notes notes{{}, warnings};
    static const QStringList kinds{u"box"_s, u"picture"_s, u"text"_s, u"bar"_s, u"needle"_s, u"arc"_s, u"scale"_s, u"map"_s, u"tires"_s, u"leaderboard"_s};
    static const QStringList wordNames{u"speed"_s, u"speed_unit"_s, u"rpm"_s, u"gear"_s, u"suggested_gear"_s, u"place"_s, u"cars"_s, u"lap"_s, u"laps"_s,
        u"lap_time"_s, u"best_time"_s, u"last_time"_s, u"total_time"_s, u"odometer"_s, u"fuel"_s, u"boost"_s, u"gap_leader"_s, u"gap_ahead"_s,
        u"gap_behind"_s, u"name_ahead"_s, u"name_behind"_s};
    static const QStringList fonts{u"text"_s, u"title"_s, u"times"_s, u"digits"_s, u"big_digits"_s, u"meter"_s};
    int drawn = 0, parts = 0;
    for (const QString &section : file.sections()) {
        if (section == u"hud"_s) {
            notes.unknown(file, section, {u"name"_s, u"author"_s, u"description"_s});
            continue;
        }
        const QString kind = section.section(u' ', 0, 0);
        if (!kinds.contains(kind)) {
            notes.warn(u"[%1] is no part of a HUD (%2)."_s.arg(section, kinds.join(u", "_s)));
            continue;
        }
        if (++parts > 400) {
            notes.warn(u"A HUD has at most 400 parts: the rest are left out."_s);
            break;
        }
        QStringList needed;
        const auto need = [&](const QString &key) {
            if (file.value(section, key).isEmpty())
                needed.append(key);
        };
        if (kind == u"box"_s || kind == u"bar"_s || kind == u"map"_s || kind == u"tires"_s)
            need(u"w"_s), need(u"h"_s);
        if (kind == u"leaderboard"_s)
            need(u"w"_s);
        if (kind == u"picture"_s)
            need(u"picture"_s);
        if (kind == u"text"_s)
            need(u"text"_s);
        if (kind == u"bar"_s || kind == u"needle"_s)
            need(u"value"_s);
        bool whole = needed.isEmpty();
        if (!whole)
            notes.warn(u"[%1] needs %2 and is not drawn."_s.arg(section, needed.join(u" and "_s)));
        if (kind == u"text"_s) {
            static const QRegularExpression word(u"\\{([^{}]*)\\}"_s);
            for (auto it = word.globalMatch(file.value(section, u"text"_s)); it.hasNext();)
                if (const QString name = it.next().captured(1).trimmed().toLower(); !wordNames.contains(name)) {
                    notes.warn(u"[%1]: there is no word {%2}, so the part is not drawn."_s.arg(section, name));
                    whole = false;
                }
            notes.choice(file, section, u"font"_s, fonts, false);
        }
        if (const QString picture = file.value(section, u"picture"_s); !picture.isEmpty() && !insideMod(picture))
            notes.warn(u"[%1]: %2 is not in the HUD's folder."_s.arg(section, picture));
        drawn += whole;
    }
    if (!drawn)
        notes.errors.append(u"Nothing of the HUD can be drawn, so the game leaves it out."_s);
    return notes.errors;
}

QStringList liveryProblems(const CarFile &file, bool pictures, QStringList *warnings)
{
    Notes notes{{}, warnings};
    const QString livery = u"livery"_s;
    QString model = file.value(livery, u"model"_s).toLower();
    if (model.startsWith("mod:"_L1))
        model.remove(0, 4);
    if (!validLabel(model))
        notes.errors.append(u"[livery] model: the label of the car it is for."_s);
    static const QRegularExpression color(u"^#?[0-9a-fA-F]{6}$"_s);
    const QString paint = file.has(livery, u"color"_s) ? file.value(livery, u"color"_s) : file.value(livery, u"colour"_s);
    if (!paint.isEmpty() && !color.match(paint).hasMatch())
        notes.errors.append(u"[livery] color: such as #C8102E, not \"%1\"."_s.arg(paint));
    else if (paint.isEmpty() && !pictures)
        notes.errors.append(u"[livery] needs a color, or pictures of its own in its folder."_s);
    for (const QString &key : {u"paint"_s, u"finish"_s})
        notes.range(file, livery, key, 0, 255, true);
    if (const QString chip = file.value(livery, u"chip"_s); !chip.isEmpty() && !chipColors(chip))
        notes.warn(u"[livery] chip: one to four colors such as #C8102E #FFFFFF, not \"%1\"."_s.arg(chip));
    return notes.errors;
}

QStringList wheelProblems(const CarFile &file, const QString &fileName, QStringList *warnings)
{
    Notes notes{{}, warnings};
    const QString wheel = u"wheel"_s, given = file.value(wheel, u"label"_s).toLower();
    const QString label = given.isEmpty() ? fileName.toLower() : given;
    static const QRegularExpression valid(u"^[a-z0-9_]{1,32}$"_s);
    if (!valid.match(label).hasMatch())
        notes.errors.append(u"Label \"%1\": use 1 to 32 characters of a-z, 0-9 and _."_s.arg(label));
    if (file.value(wheel, u"model"_s).isEmpty() && file.value(wheel, u"menu"_s).isEmpty() && file.value(wheel, u"race"_s).isEmpty())
        notes.errors.append(u"[wheel] has no model (model = <file>.glb)."_s);
    const bool sold = !QStringList{u"no"_s, u"false"_s, u"off"_s, u"0"_s}.contains(file.value(wheel, u"for_sale"_s).toLower());
    if (sold && file.value(wheel, u"brand"_s).isEmpty())
        notes.errors.append(u"[wheel] has no brand (the wheel shop's maker), and it is for sale."_s);
    notes.range(file, u"shape"_s, u"depth"_s, 0.25, 4, true);
    notes.range(file, u"shape"_s, u"dish"_s, -0.5, 0.5, true);
    notes.range(file, u"shape"_s, u"lip"_s, 0.25, 4, true);
    return notes.errors;
}

QStringList modChipProblems(const CarFile &modIni)
{
    QStringList out;
    for (const auto &[name, value] : modIni.entries(u"chips"_s))
        if (!chipColors(value))
            out.append(u"[chips] %1: one to four colors such as #C8102E #FFFFFF, not \"%2\"."_s.arg(name, value));
    return out;
}
