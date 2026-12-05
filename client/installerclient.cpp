#include "installerclient.h"

#include <QCoreApplication>
#include <QDir>
#include <QFileInfo>
#include <QJsonDocument>
#include <QProcess>

InstallerClient::InstallerClient(QObject *parent) : QObject(parent) {}

QString InstallerClient::program() const
{
    return bundled(QStringLiteral("gtmodinstall"));
}

QString InstallerClient::carPortProgram() const
{
    return bundled(QStringLiteral("gtcarport"));
}

QString InstallerClient::bundled(const QString &name)
{
#ifdef Q_OS_WIN
    const QString filename = name + QStringLiteral(".exe");
#else
    const QString filename = name;
#endif
    const QDir here(QCoreApplication::applicationDirPath());
    for (const QString &relative : {filename, QStringLiteral("usr/bin/") + filename, QStringLiteral("../") + filename}) {
        const QFileInfo candidate(here.filePath(relative));
        if (candidate.isFile() && candidate.isExecutable())
            return candidate.absoluteFilePath();
    }
    return {};
}

bool InstallerClient::available() const
{
    return !program().isEmpty();
}

void InstallerClient::run(const QString &folder, const QStringList &arguments, Completion completion)
{
    const QString executable = program();
    if (executable.isEmpty()) {
        completion(1, {}, QStringLiteral("The mod installer helper is missing."));
        return;
    }
    auto *process = new QProcess(this);
    connect(process, &QProcess::errorOccurred, this,
        [process, completion](QProcess::ProcessError error) {
            if (error == QProcess::FailedToStart) {
                process->deleteLater();
                completion(1, {}, process->errorString());
            }
        });
    connect(process, &QProcess::finished, this, [process, completion](int code, QProcess::ExitStatus status) {
        process->deleteLater();
        const auto result = QJsonDocument::fromJson(process->readAllStandardOutput()).object();
        QString error = QString::fromUtf8(process->readAllStandardError()).trimmed();
        if (status != QProcess::NormalExit) {
            code = 1;
            error = QStringLiteral("The mod installer stopped unexpectedly.");
        } else if (code == 0 && !result.value(QStringLiteral("installed")).isArray()) {
            code = 1;
            error = QStringLiteral("The mod installer returned an invalid result.");
        }
        completion(code, result, error);
    });
    process->start(executable, QStringList{QStringLiteral("-mods"), folder} + arguments);
}
