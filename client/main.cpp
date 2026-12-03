#include "mainwindow.h"

#include <QApplication>
#include <QCommandLineParser>
#include <QMainWindow>
#include <QUrl>

int main(int argc, char **argv)
{
    QApplication app(argc, argv);
    QCoreApplication::setOrganizationName(QStringLiteral("GTModManager"));
    QCoreApplication::setApplicationName(QStringLiteral("GT Mod Manager"));
    QCommandLineParser parser;
    parser.addHelpOption();
    const QCommandLineOption repository(
        QStringLiteral("repository"), QStringLiteral("Repository origin"), QStringLiteral("url"),
        QStringLiteral("https://gtmods.privatedns.org"));
    parser.addOption(repository);
    parser.process(app);
    const QUrl origin(parser.value(repository));
    if (!origin.isValid() || origin.host().isEmpty() || !origin.userInfo().isEmpty() ||
        (origin.scheme() != QStringLiteral("https") && origin.scheme() != QStringLiteral("http")) ||
        (origin.path() != QStringLiteral("/") && !origin.path().isEmpty()) ||
        origin.hasQuery() || origin.hasFragment()) {
        parser.showHelp(1);
    }
    auto window = createMainWindow(origin);
    window->show();
    return app.exec();
}
