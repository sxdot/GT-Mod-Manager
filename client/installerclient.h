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

private:
    QString program() const;
    static QString bundled(const QString &name);
};
