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

#include <QTemporaryFile>
#include <QUrl>

#include <cerrno>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <dlfcn.h>
#include <mutex>
#include <unistd.h>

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

int openDisc(const char *encoded);

// The converter (libgtcarport.so, built from converter/): gtcarport's arguments, with its standard output and error
// caught in files while it runs. One conversion at a time: they share the process's standard output.
int runConverter(const QStringList &arguments, QByteArray *output, QByteArray *errors)
{
    static std::mutex running;
    const std::lock_guard<std::mutex> lock(running);
    using Entry = int (*)(int, char **);
    static const Entry entry = [] {
        void *library = dlopen("libgtcarport.so", RTLD_NOW | RTLD_LOCAL);
        if (!library)
            return Entry(nullptr);
        using SetOpener = void (*)(int (*)(const char *));
        if (auto setOpener = reinterpret_cast<SetOpener>(dlsym(library, "gtcarport_set_opener")))
            setOpener(openDisc);
        return reinterpret_cast<Entry>(dlsym(library, "gtcarport_run"));
    }();
    if (!entry) {
        *errors = "The gtcarport converter is missing from this installation.";
        return 127;
    }
    const QString cache = QStandardPaths::writableLocation(QStandardPaths::CacheLocation);
    QDir().mkpath(cache);
    QTemporaryFile out(cache + QStringLiteral("/gtcarport-XXXXXX")), err(cache + QStringLiteral("/gtcarport-XXXXXX"));
    if (!out.open() || !err.open()) {
        *errors = "Could not create the converter's report files.";
        return 1;
    }
    QList<QByteArray> args{QByteArrayLiteral("gtcarport")};
    for (const QString &argument : arguments)
        args.append(argument.toUtf8());
    std::vector<char *> argv;
    for (QByteArray &arg : args)
        argv.push_back(arg.data());
    argv.push_back(nullptr);

    std::fflush(stdout);
    std::fflush(stderr);
    const int savedOut = dup(STDOUT_FILENO), savedErr = dup(STDERR_FILENO);
    dup2(out.handle(), STDOUT_FILENO);
    dup2(err.handle(), STDERR_FILENO);
    const int code = entry(int(args.size()), argv.data());
    std::fflush(stdout);
    std::fflush(stderr);
    dup2(savedOut, STDOUT_FILENO);
    dup2(savedErr, STDERR_FILENO);
    close(savedOut);
    close(savedErr);
    out.seek(0);
    err.seek(0);
    *output = out.read(8 << 20);
    *errors = err.read(1 << 20);
    return code;
}

// The installer's carport callback: arguments one a line, the report (standard output, then error) as malloc'd text.
int carPortDocuments(void *, const char *arguments, char **report)
{
    QByteArray output, errors;
    const int code = runConverter(QString::fromUtf8(arguments).split(u'\n'), &output, &errors);
    const QByteArray text = output + errors;
    *report = static_cast<char *>(std::malloc(text.size() + 1));
    std::memcpy(*report, text.constData(), text.size() + 1);
    return code;
}

// Disc images the player picked are content URIs, which this process may read but not open by path: the converter
// gets "/gtmm-content/<percent-encoded URI>" and opens it through openDisc (converter/gtcarport.cpp).
struct OpenDiscs {
    QString path(const QString &argument)
    {
        if (!argument.startsWith(QStringLiteral("content://")))
            return argument;
        return QStringLiteral("/gtmm-content/") + QString::fromLatin1(QUrl::toPercentEncoding(argument));
    }
};

int openDisc(const char *encoded)
{
    const QString uri = QUrl::fromPercentEncoding(QByteArray(encoded));
    return QJniObject::callStaticMethod<jint>(folders, "openDisc", "(Landroid/content/Context;Ljava/lang/String;)I",
        context().object(), QJniObject::fromString(uri).object<jstring>());
}

// The gtmodinstall program's flags, as the library's JSON request.
QJsonObject request(const QStringList &arguments, OpenDiscs &discs)
{
    QJsonObject json{{QStringLiteral("operation"), QStringLiteral("list")}, {QStringLiteral("mods"), QStringLiteral("mods")},
        {QStringLiteral("tempDir"), QStandardPaths::writableLocation(QStandardPaths::CacheLocation)}};
    for (qsizetype i = 0; i < arguments.size(); ++i) {
        const QString flag = arguments[i].mid(1);
        if (flag == QStringLiteral("allow-overlaps"))
            json[QStringLiteral("allowOverlaps")] = true;
        else if (flag == QStringLiteral("disc-cars"))
            json[flag] = true;
        else if (i + 1 < arguments.size())
            json[flag] = discs.path(arguments[++i]);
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
#if defined(Q_OS_ANDROID) && defined(GTMM_ANDROID_CARPORT)
    return QStringLiteral("gtcarport"); // libgtcarport.so, which the app calls
#endif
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
    QPointer<InstallerClient> self(this);
    QThreadPool::globalInstance()->start([self, folder, arguments, completion] {
        OpenDiscs discs;
        const QByteArray json = QJsonDocument(request(arguments, discs)).toJson(QJsonDocument::Compact);
        Folder data{QJniObject::fromString(folder)};
        GtmmDocuments documents{&data, statDocument, listDocuments, openDocument, makeFolder, moveDocument, removeDocument,
#ifdef GTMM_ANDROID_CARPORT
            carPortDocuments
#else
            nullptr
#endif
        };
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

void InstallerClient::runCarPort(const QStringList &arguments, CarPortCompletion completion)
{
#ifdef Q_OS_ANDROID
    QPointer<InstallerClient> self(this);
    QThreadPool::globalInstance()->start([self, arguments, completion] {
        QByteArray output, errors;
        int code;
        {
            OpenDiscs discs;
            QStringList paths;
            for (const QString &argument : arguments)
                paths.append(discs.path(argument));
            code = runConverter(paths, &output, &errors);
        }
        QMetaObject::invokeMethod(qApp, [self, code, output, errors, completion] {
            if (self)
                completion(code, QString::fromUtf8(output), QString::fromUtf8(errors));
        });
    });
#else
    const QString converter = carPortProgram();
    if (converter.isEmpty()) {
        completion(1, {}, QStringLiteral("The gtcarport converter is missing from this installation."));
        return;
    }
    auto *process = new QProcess(this);
    process->setWorkingDirectory(QFileInfo(converter).absolutePath());
    connect(process, &QProcess::errorOccurred, this, [process, completion](QProcess::ProcessError error) {
        if (error != QProcess::FailedToStart)
            return;
        process->deleteLater();
        completion(1, {}, QStringLiteral("Could not start gtcarport: %1").arg(process->errorString()));
    });
    connect(process, &QProcess::finished, this, [process, completion](int code, QProcess::ExitStatus status) {
        process->deleteLater();
        completion(status == QProcess::NormalExit ? code : 1, QString::fromUtf8(process->readAllStandardOutput()),
            QString::fromUtf8(process->readAllStandardError()).trimmed());
    });
    process->start(converter, arguments);
#endif
}
