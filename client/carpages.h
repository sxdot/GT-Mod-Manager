#pragma once

#include "carfile.h"

#include <QWidget>

#include <functional>
#include <memory>

// What the Hybrid and INI Editor pages need from the window.
struct CarServices {
    // A game's mods folder; `choose`: ask for it when it is not known.
    std::function<QString(const QString &game, bool choose)> modsFolder;
    // The cars of a game's disc (empty with a message when there is none); `ask`: let the player choose the disc.
    using SpecsDone = std::function<void(const QList<CarSpec> &cars, const QString &error)>;
    std::function<void(const QString &game, bool ask, SpecsDone done)> specs;
    // Saves a car file of a mod through the installer: an empty error means it is saved.
    std::function<void(const QString &modsFolder, const QString &mod, const QString &file, const QString &source,
                       std::function<void(const QString &error)> done)> save;
    // A GT3 car's dealer pictures, as <folder>/<name>.png and <folder>/<name>_thumb.png: of a car of the disc by its label,
    // or of a .glb body by its path.
    std::function<void(const QString &car, const QString &folder, const QString &name, std::function<void(const QString &error)> done)> pictures;
    std::function<bool(const QString &game)> gameRunning;
    std::function<void(const QString &text)> status;
    std::function<void(const QString &game, const QString &path)> edit;
};

class HybridPage : public QWidget {
public:
    HybridPage(CarServices services, QWidget *parent);
    ~HybridPage() override;
    // The page is shown: reads the mods folder and the disc again.
    void activate();

private:
    struct Private;
    std::unique_ptr<Private> d;
};

class IniEditorPage : public QWidget {
public:
    IniEditorPage(CarServices services, QWidget *parent);
    ~IniEditorPage() override;
    void activate();
    void open(const QString &game, const QString &path);
    // False: the player keeps editing unsaved changes.
    bool confirmLeave();

private:
    struct Private;
    std::unique_ptr<Private> d;
};
