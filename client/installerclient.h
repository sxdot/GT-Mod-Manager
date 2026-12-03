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
    void run(const QString &folder, const QStringList &arguments, Completion completion);

private:
    QString program() const;
};
