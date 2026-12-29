#pragma once

// What the R-Spec games read in a mod beyond GT4 Revisited's car files: GT4 R-Spec (specii, GT4 SpecII Revisited) and
// Tourist Trophy: R-Spec (tt-rspec). Each check returns what stops the game from loading the file and adds what it would
// ignore to `warnings`. No widgets here. The rules are those of the games' own readers (src/gt4r/formats/db/mod_cars.cpp,
// mod_makers.cpp, formats/course/course_recipe.cpp, race/mod_hud.cpp and src/tt/mod_rig.cpp).

#include "carfile.h"

#include <QStringList>

// GT4 R-Spec's own parts of a car file: [parts], [sounds], [exhaust_smoke], [model] wing and the like, and keys it does not know.
QStringList rspecCarProblems(const CarFile &file, QStringList *warnings);
// Tourist Trophy: R-Spec's own parts of a bike file ([bike] read as [car]): [rig], [career], gears.
QStringList bikeProblems(const CarFile &file, QStringList *warnings);

// courses/<label>.ini. hasOwnFile: the mod has files/crs/<label>.
QStringList courseProblems(const CarFile &file, const QString &label, bool hasOwnFile, const QString &game, QStringList *warnings);
// events/<name>.ini, makers/<key>.ini, huds/<name>/hud.ini (or huds/<name>.ini), a livery's file (pictures: its folder has
// some) and wheels/<label>.ini.
QStringList eventProblems(const CarFile &file, QStringList *warnings);
QStringList makerProblems(const CarFile &file, const QString &key, QStringList *warnings);
QStringList hudProblems(const CarFile &file, QStringList *warnings);
QStringList liveryProblems(const CarFile &file, bool pictures, QStringList *warnings);
QStringList wheelProblems(const CarFile &file, const QString &fileName, QStringList *warnings);
// mod.ini [chips]: the dealer's paint chips of the mod's cars.
QStringList modChipProblems(const CarFile &modIni);
