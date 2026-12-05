#include "installerclient.h"

#include <QCoreApplication>
#include <QDir>
#include <QFileInfo>
#include <QJsonDocument>
#include <QProcess>

#ifdef Q_OS_ANDROID
#include <QJniObject>
#include <QJsonArray>
#include <QPointer>
#include <QStandardPaths>
#include <QThreadPool>

#include <cerrno>
#include <cstdlib>
#include <cstring>

#include "gtmodinstall.h"

// The installer library (server/cmd/gtmodinstall-android) reaches the game's folder through these callbacks, which
// call GameFolders (android/src) with the folder's tree URI. They run on the installer's threads.
namespace {
struct Folder {
    QJniObject tree;
};

QJniObject context()
{
    return QJniObject(QNativeInterface::QAndroidApplication::context());
}

QJniObject jpath(const char *path)
{
    return QJniObject::fromString(QString::fromUtf8(path));
}

constexpr const char *folders = "org/gtmods/manager/GameFolders";

int statDocument(void *data, const char *path, long long *size, long long *mtime, int *dir)
{
    const QString answer = QJniObject::callStaticMethod<jstring>(folders, "stat",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(path).object<jstring>()).toString();
    const QStringList parts = answer.split(u' ');
    if (parts.size() != 3)
        return -ENOENT;
    *dir = parts[0] == QStringLiteral("d");
    *size = parts[1].toLongLong();
    *mtime = parts[2].toLongLong();
    return 0;
}

char *listDocuments(void *data, const char *path, int *error)
{
    const QJniObject answer = QJniObject::callStaticMethod<jstring>(folders, "list",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(path).object<jstring>());
    if (!answer.isValid()) {
        *error = -ENOENT;
        return nullptr;
    }
    const QByteArray text = answer.toString().toUtf8();
    char *list = static_cast<char *>(std::malloc(text.size() + 1));
    std::memcpy(list, text.constData(), text.size() + 1);
    return list;
}

int openDocument(void *data, const char *path, int flags)
{
    return QJniObject::callStaticMethod<jint>(folders, "open",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;I)I",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(path).object<jstring>(), jint(flags));
}

int makeFolder(void *data, const char *path)
{
    return QJniObject::callStaticMethod<jint>(folders, "mkdir",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)I",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(path).object<jstring>());
}

int moveDocument(void *data, const char *from, const char *to)
{
    return QJniObject::callStaticMethod<jint>(folders, "move",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;Ljava/lang/String;)I",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(from).object<jstring>(),
        jpath(to).object<jstring>());
}

int removeDocument(void *data, const char *path)
{
    return QJniObject::callStaticMethod<jint>(folders, "remove",
        "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)I",
        context().object(), static_cast<Folder *>(data)->tree.object<jstring>(), jpath(path).object<jstring>());
}

// The gtmodinstall program's flags, as the library's JSON request.
QJsonObject request(const QStringList &arguments)
{
    QJsonObject json{{QStringLiteral("operation"), QStringLiteral("list")}, {QStringLiteral("mods"), QStringLiteral("mods")},
        {QStringLiteral("tempDir"), QStandardPaths::writableLocation(QStandardPaths::CacheLocation)}};
    for (qsizetype i = 0; i < arguments.size(); ++i) {
        const QString flag = arguments[i].mid(1);
        if (flag == QStringLiteral("allow-overlaps"))
            json[QStringLiteral("allowOverlaps")] = true;
        else if (i + 1 < arguments.size())
            json[flag] = arguments[++i];
    }
    return json;
}
}
#endif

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
#ifdef Q_OS_ANDROID
    return true;
#else
    return !program().isEmpty();
#endif
}

void InstallerClient::run(const QString &folder, const QStringList &arguments, Completion completion)
{
#ifdef Q_OS_ANDROID
    // folder: the game's folder (its tree URI), which holds the mods folder.
    const QByteArray json = QJsonDocument(request(arguments)).toJson(QJsonDocument::Compact);
    QPointer<InstallerClient> self(this);
    QThreadPool::globalInstance()->start([self, folder, json, completion] {
        Folder data{QJniObject::fromString(folder)};
        GtmmDocuments documents{&data, statDocument, listDocuments, openDocument, makeFolder, moveDocument, removeDocument};
        char *answer = GtmmRun(const_cast<char *>(json.constData()), &documents);
        const QJsonObject response = QJsonDocument::fromJson(answer).object();
        GtmmFree(answer);
        QMetaObject::invokeMethod(qApp, [self, response, completion] {
            if (!self)
                return;
            int code = response.value(QStringLiteral("code")).toInt(1);
            QString error = response.value(QStringLiteral("error")).toString();
            const QJsonObject result = response.value(QStringLiteral("result")).toObject();
            if (code == 0 && !result.value(QStringLiteral("installed")).isArray()) {
                code = 1;
                error = QStringLiteral("The mod installer returned an invalid result.");
            }
            completion(code, result, error);
        });
    });
    return;
#endif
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
