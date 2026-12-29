#pragma once

// Car files (mods/<mod>/cars/<label>.ini) of GT3 and GT4 Revisited: their text, the keys the games read, and parts
// taken from other cars. No widgets here: carpages.cpp has the Hybrid and INI Editor pages.

#include <QHash>
#include <QList>
#include <QPair>
#include <QString>
#include <QStringList>

// An INI file kept as its lines, so that comments, order and keys this app does not know survive an edit. Names match
// whatever their letter case, and of a key written twice the last one counts, as the games read them.
class CarFile {
public:
    CarFile() = default;
    explicit CarFile(const QString &text);
    QString text() const;

    // Section names in order, each once.
    QStringList sections() const;
    // A section's keys and values in order (comments left out).
    QList<QPair<QString, QString>> entries(const QString &section) const;
    QString value(const QString &section, const QString &key) const;
    bool has(const QString &section, const QString &key) const;
    // Sets a value, keeping the line's comment; an empty value removes the key (the games read "key =" as a value).
    void set(const QString &section, const QString &key, const QString &value);
    void remove(const QString &section, const QString &key);
    void removeSection(const QString &section);
    // Replaces every key of a section.
    void setEntries(const QString &section, const QList<QPair<QString, QString>> &entries);

private:
    struct Line {
        QString text;
        QString section; // lower case
        QString key;     // lower case; empty: not a key line
        bool header = false;
    };
    static Line parseLine(const QString &text, QString &section);
    int find(const QString &section, const QString &key) const;
    int insertAt(const QString &section);
    QList<Line> lines_;
    QString eol_ = QStringLiteral("\n");
};

struct CarField {
    enum Kind { Text, Number, Whole, YesNo, Choice, Suggest, Donor, Sound, Maker, Curve, Gears, Tire };
    QString section, key, label;
    Kind kind = Text;
    QStringList choices; // Choice: the only values; Suggest: common ones (others may be typed)
    QString unit, help;
    double least = 0, most = 0; // Number and Whole, when most > least
};
// The keys a game ("gt3r", "gt4r" or "specii") reads, in the order a car file lists them.
const QList<CarField> &carFields(const QString &game);
// Section name -> the title the editor shows.
QString sectionTitle(const QString &section);

// A car whose parts can be used: its figures by "section.key", as a car file says them.
struct CarSpec {
    QString label, name, maker;
    int year = 0;
    QHash<QString, QString> values;

    QString value(const QString &key) const { return values.value(key); }
    QString title() const;
    QString engineText() const;
};
// gtcarport's `specs` answer.
QList<CarSpec> parseCarSpecs(const QString &output);
// A mod car's figures: its own values over its donor's (null: unknown).
CarSpec resolveCar(const CarFile &file, const CarSpec *donor);

// GT3 takes an exported disc car wholly from its records file: the file's body, engine, drivetrain, tires and donor
// are not read. GT4 does so only when the donor is not on the player's disc.
bool usesRecords(const CarFile &file, const QString &game);

enum class CarPart { Engine, Sound, Drive, Gearbox, Tires, Body };
// Whether `from` has the part.
bool hasPart(const CarSpec &from, CarPart part);
// Puts the part of `from` into the file in place of its own.
void applyPart(CarFile &file, CarPart part, const CarSpec &from);
// The engine's torque and power in the file times `factor` (the engine is written out when the file leaves it to `stock`).
void scaleEngine(CarFile &file, const CarSpec &stock, double factor);
void scaleWeight(CarFile &file, const CarSpec &stock, double factor);

QList<QPair<double, double>> parseCurve(const QString &text, bool *ok = nullptr); // rpm, N m
QString formatCurve(const QList<QPair<double, double>> &curve);
// The curve's peak power in PS with the output factor.
double peakPower(const QString &curve, double outputPercent);

// What stops the game from loading the file, then (warnings) what it would ignore or cut.
QStringList carProblems(const CarFile &file, const QString &game, QStringList *warnings = nullptr);

// A label from a name: a-z, 0-9 and _, at most 40 characters.
QString labelFrom(const QString &name);
bool validLabel(const QString &label);
// A value that stays one value in an INI file.
QString oneLine(QString text);
