#pragma once

#include <QJsonObject>
#include <QObject>
#include <QStringList>

#include <functional>

class QProcess;

class InstallerClient final : public QObject {
public:
    using Completion = std::function<void(int, const QJsonObject &, const QString &)>;

    explicit InstallerClient(QObject *parent = nullptr);
    bool available() const;
    // The bundled gtcarport converter (a GT4 Revisited car mod as a GT3 Revisited one); empty when missing.
    QString carPortProgram() const;
    void run(const QString &folder, const QStringList &arguments, Completion completion);
    // Runs the converter itself (gtcarport's list mode): its exit status, standard output and error.
    using CarPortCompletion = std::function<void(int, const QString &, const QString &)>;
    void runCarPort(const QStringList &arguments, CarPortCompletion completion);
    // A helper program shipped next to the app (without its .exe suffix); empty when missing.
    static QString bundled(const QString &name);

private:
    QString program() const;
};
